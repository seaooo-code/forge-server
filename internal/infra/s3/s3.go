package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

const defaultPresignTTL = 15 * time.Minute

// S3 请求的超时。SDK 默认拨号 30 秒、不限制等待响应头，失败后还会重试 2 次：对象存储网络不通时，
// 一个请求要挂 90 秒以上，控制台和 manifest 接口一直等到网关超时。这里只限制建连和等待响应头，
// 不设整体超时：下载产物是流式转发给客户端的，上传大文件也需要时间，整体超时会把正常的大文件请求截断。
const (
	dialTimeout           = 5 * time.Second
	tlsHandshakeTimeout   = 5 * time.Second
	responseHeaderTimeout = 30 * time.Second
)

// httpClient 被所有 S3 客户端共用。每次请求都会按存储配置新建 Client，共用一个 HTTP 客户端才能复用连接。
var httpClient = newHTTPClient(dialTimeout, tlsHandshakeTimeout, responseHeaderTimeout)

func newHTTPClient(dial time.Duration, tlsHandshake time.Duration, responseHeader time.Duration) *awshttp.BuildableClient {
	return awshttp.NewBuildableClient().
		WithDialerOptions(func(dialer *net.Dialer) {
			dialer.Timeout = dial
		}).
		WithTransportOptions(func(transport *http.Transport) {
			transport.TLSHandshakeTimeout = tlsHandshake
			transport.ResponseHeaderTimeout = responseHeader
		})
}

var ErrInvalidKey = errors.New("s3 object key is required")

// ErrObjectNotFound 表示对象不在 bucket 里（HTTP 404）。GetObject 返回的错误会包含它，调用方用 errors.Is 判断。
var ErrObjectNotFound = errors.New("s3 object not found")

type Options struct {
	Region          string
	Bucket          string
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	ForcePathStyle  bool
	PresignTTL      time.Duration
}

type Client struct {
	bucket     string
	presignTTL time.Duration
	client     *awss3.Client
	presigner  *awss3.PresignClient
}

type Object struct {
	Body          io.ReadCloser
	ContentType   string
	ContentLength int64
	ETag          string
	// ContentRange 只在按区间读取时有值。
	ContentRange string
}

func NewClient(opts Options) (*Client, error) {
	return newClient(opts, httpClient)
}

func newClient(opts Options, httpClient aws.HTTPClient) (*Client, error) {
	bucket := strings.TrimSpace(opts.Bucket)
	if bucket == "" {
		return nil, errors.New("s3 bucket is required")
	}

	region := strings.TrimSpace(opts.Region)
	if region == "" {
		return nil, errors.New("s3 region is required")
	}

	endpoint := strings.TrimSpace(opts.Endpoint)
	if endpoint != "" {
		parsedEndpoint, err := url.Parse(endpoint)
		if err != nil || parsedEndpoint.Scheme == "" || parsedEndpoint.Host == "" {
			return nil, fmt.Errorf("parse s3 endpoint: expected absolute URL")
		}
	}

	accessKeyID := strings.TrimSpace(opts.AccessKeyID)
	secretAccessKey := strings.TrimSpace(opts.SecretAccessKey)
	sessionToken := strings.TrimSpace(opts.SessionToken)
	if accessKeyID == "" || secretAccessKey == "" {
		return nil, errors.New("s3 access key and secret access key are required")
	}

	options := awss3.Options{
		Region:       region,
		Credentials:  credentials.NewStaticCredentialsProvider(accessKeyID, secretAccessKey, sessionToken),
		UsePathStyle: opts.ForcePathStyle,
		HTTPClient:   httpClient,
	}
	if endpoint != "" {
		options.BaseEndpoint = aws.String(endpoint)
	}
	client := awss3.New(options)

	presignTTL := opts.PresignTTL
	if presignTTL == 0 {
		presignTTL = defaultPresignTTL
	}
	if presignTTL < 0 {
		return nil, errors.New("s3 presign ttl must not be negative")
	}

	return &Client{
		bucket:     bucket,
		presignTTL: presignTTL,
		client:     client,
		presigner:  awss3.NewPresignClient(client),
	}, nil
}

func (c *Client) Bucket() string {
	return c.bucket
}

func (c *Client) HeadBucket(ctx context.Context) error {
	if _, err := c.client.HeadBucket(ctx, &awss3.HeadBucketInput{
		Bucket: aws.String(c.bucket),
	}); err != nil {
		return fmt.Errorf("head s3 bucket %s: %w", c.bucket, err)
	}
	return nil
}

func (c *Client) PutObject(ctx context.Context, key string, body io.Reader, contentType string) error {
	if strings.TrimSpace(key) == "" {
		return ErrInvalidKey
	}

	input := &awss3.PutObjectInput{
		Bucket: aws.String(c.bucket),
		Key:    aws.String(key),
		Body:   body,
	}
	if contentType != "" {
		input.ContentType = aws.String(contentType)
	}

	if _, err := c.client.PutObject(ctx, input); err != nil {
		return fmt.Errorf("put s3 object %s/%s: %w", c.bucket, key, err)
	}
	return nil
}

func (c *Client) GetObject(ctx context.Context, key string) (Object, error) {
	return c.GetObjectRange(ctx, key, "")
}

// GetObjectRange 读取对象；rangeHeader 非空时按 HTTP Range 只读一段，例如 bytes=100-。
func (c *Client) GetObjectRange(ctx context.Context, key string, rangeHeader string) (Object, error) {
	if strings.TrimSpace(key) == "" {
		return Object{}, ErrInvalidKey
	}

	input := &awss3.GetObjectInput{
		Bucket: aws.String(c.bucket),
		Key:    aws.String(key),
	}
	if rangeHeader != "" {
		input.Range = aws.String(rangeHeader)
	}
	output, err := c.client.GetObject(ctx, input)
	if err != nil {
		if isNotFound(err) {
			err = errors.Join(ErrObjectNotFound, err)
		}
		return Object{}, fmt.Errorf("get s3 object %s/%s: %w", c.bucket, key, err)
	}

	return Object{
		Body:          output.Body,
		ContentType:   aws.ToString(output.ContentType),
		ContentLength: aws.ToInt64(output.ContentLength),
		ETag:          aws.ToString(output.ETag),
		ContentRange:  aws.ToString(output.ContentRange),
	}, nil
}

func (c *Client) DeleteObject(ctx context.Context, key string) error {
	if strings.TrimSpace(key) == "" {
		return ErrInvalidKey
	}

	if _, err := c.client.DeleteObject(ctx, &awss3.DeleteObjectInput{
		Bucket: aws.String(c.bucket),
		Key:    aws.String(key),
	}); err != nil {
		return fmt.Errorf("delete s3 object %s/%s: %w", c.bucket, key, err)
	}
	return nil
}

func (c *Client) PresignGetObject(ctx context.Context, key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", ErrInvalidKey
	}

	request, err := c.presigner.PresignGetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(c.bucket),
		Key:    aws.String(key),
	}, func(options *awss3.PresignOptions) {
		options.Expires = c.presignTTL
	})
	if err != nil {
		return "", fmt.Errorf("presign get s3 object %s/%s: %w", c.bucket, key, err)
	}
	return request.URL, nil
}

func (c *Client) PresignPutObject(ctx context.Context, key string, contentType string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", ErrInvalidKey
	}

	input := &awss3.PutObjectInput{
		Bucket: aws.String(c.bucket),
		Key:    aws.String(key),
	}
	if contentType != "" {
		input.ContentType = aws.String(contentType)
	}

	request, err := c.presigner.PresignPutObject(ctx, input, func(options *awss3.PresignOptions) {
		options.Expires = c.presignTTL
	})
	if err != nil {
		return "", fmt.Errorf("presign put s3 object %s/%s: %w", c.bucket, key, err)
	}
	return request.URL, nil
}

// isNotFound 判断 S3 返回的是对象不存在：HTTP 404，或错误码 NoSuchKey / NotFound（兼容服务的写法不一）。
func isNotFound(err error) bool {
	var respErr *awshttp.ResponseError
	if errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return true
		}
	}
	return false
}
