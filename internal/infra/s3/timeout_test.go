package s3

import (
	"context"
	"net"
	"testing"
	"time"
)

// 对象存储接受连接但一直不响应时，请求按响应头超时失败（含 SDK 重试），而不是一直挂着。
func TestRequestFailsWhenStorageNeverResponds(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			// 读走请求但从不回复，连接留到测试结束。
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()

	client, err := newClient(Options{
		Region:          "us-east-1",
		Bucket:          "forge-test",
		Endpoint:        "http://" + listener.Addr().String(),
		AccessKeyID:     "ak",
		SecretAccessKey: "sk",
		ForcePathStyle:  true,
	}, newHTTPClient(time.Second, time.Second, 100*time.Millisecond))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	started := time.Now()
	err = client.HeadBucket(context.Background())
	if err == nil {
		t.Fatal("expected head bucket to fail on a storage that never responds")
	}
	// SDK 默认共尝试 3 次，两次重试前分别随机等待最多 2 秒和 4 秒，加上 3 次响应头超时，最长约 6.3 秒。
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("expected response header timeout to stop the request quickly, took %v", elapsed)
	}
}

// 共用的 HTTP 客户端带着建连、TLS 握手和响应头超时，但没有整体超时，大文件下载和上传不会被截断。
func TestSharedHTTPClientTimeouts(t *testing.T) {
	transport := httpClient.GetTransport()
	if got := httpClient.GetDialer().Timeout; got != dialTimeout {
		t.Fatalf("dial timeout = %v, want %v", got, dialTimeout)
	}
	if transport.TLSHandshakeTimeout != tlsHandshakeTimeout || transport.ResponseHeaderTimeout != responseHeaderTimeout {
		t.Fatalf("transport timeouts = %v / %v", transport.TLSHandshakeTimeout, transport.ResponseHeaderTimeout)
	}
	if httpClient.GetTimeout() != 0 {
		t.Fatalf("shared client must not set an overall timeout, got %v", httpClient.GetTimeout())
	}
}
