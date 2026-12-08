package postgres

import "errors"

// SecretBox 加解密落库的敏感字段，实现见 secretbox.Box。
// S3 Secret Access Key 和 GitHub App 私钥、webhook secret 由仓储在写入前加密、读出后解密，密文不出 postgres 包。
type SecretBox interface {
	Encrypt(plaintext string) (string, error)
	Decrypt(ciphertext string) (string, error)
}

var errSecretBoxNotConfigured = errors.New("postgres: secretbox not configured")

func encryptSecret(secrets SecretBox, plaintext string) (string, error) {
	if secrets == nil {
		return "", errSecretBoxNotConfigured
	}
	return secrets.Encrypt(plaintext)
}

func decryptSecret(secrets SecretBox, ciphertext string) (string, error) {
	if secrets == nil {
		return "", errSecretBoxNotConfigured
	}
	return secrets.Decrypt(ciphertext)
}
