package postgres

import (
	"bytes"
	"testing"

	"forge-server/internal/infra/secretbox"
)

// integrationSecrets 返回测试用的 secretbox，密钥固定，只用于测试库。
func integrationSecrets(t *testing.T) *secretbox.Box {
	t.Helper()
	box, err := secretbox.New(bytes.Repeat([]byte{7}, secretbox.KeySize))
	if err != nil {
		t.Fatalf("secretbox: %v", err)
	}
	return box
}
