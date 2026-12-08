package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"forge-server/internal/domain"
)

// 000014 把存量明文改成密文：S3 Secret Access Key、GitHub App 私钥和 webhook secret 改名后加密，
// 仓储读出的仍是原值；转换可以重复执行，不会把密文再加密一遍。
func TestIntegrationMigrationEncryptsPlainSecrets(t *testing.T) {
	pool := newScratchDatabasePool(t)
	ctx := context.Background()
	secrets := integrationSecrets(t)

	before := fstest.MapFS{}
	files, err := migrationFiles(os.DirFS("../../../migrations"))
	if err != nil {
		t.Fatalf("migration files: %v", err)
	}
	for _, file := range files {
		if file >= "000014" {
			break
		}
		content, err := os.ReadFile("../../../migrations/" + file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		before[file] = &fstest.MapFile{Data: content}
	}
	if err := runMigrations(ctx, pool, before, nil); err != nil {
		t.Fatalf("apply migrations before 000014: %v", err)
	}

	const pem = "-----BEGIN RSA PRIVATE KEY-----\nplain\n-----END RSA PRIVATE KEY-----"
	for _, statement := range []string{
		`insert into tenants (id, name, status, sort_order) values ('tnt-secret', 't', 'active', 1)`,
		`insert into users (id, tenant_id, name) values ('user-secret', 'tnt-secret', 'owner')`,
		`insert into storage_configurations (id, tenant_id, name, adapter, bucket, endpoint, region, owner_user_id, access_key_id, secret_access_key, status, sort_order)
			values ('storage-secret', 'tnt-secret', 's', 'S3', 'b', 'http://s3.example.com', 'r', 'user-secret', 'ak', 'sk-plain', 'healthy', 1)`,
		`insert into code_source_app_configs (tenant_id, provider, provider_app_id, app_slug, private_key, webhook_secret)
			values ('tnt-secret', 'github', '1', 'forge', '` + pem + `', 'whs-plain')`,
	} {
		if _, err := pool.Exec(ctx, statement); err != nil {
			t.Fatalf("seed plain secrets: %v", err)
		}
	}

	if err := RunMigrations(ctx, pool, "../../../migrations", secrets); err != nil {
		t.Fatalf("run 000014: %v", err)
	}

	var storageSecret, privateKey, webhookSecret string
	if err := pool.QueryRow(ctx, `select secret_access_key_encrypted from storage_configurations where id = 'storage-secret'`).Scan(&storageSecret); err != nil {
		t.Fatalf("read storage secret: %v", err)
	}
	if err := pool.QueryRow(ctx, `select private_key_encrypted, webhook_secret_encrypted from code_source_app_configs where tenant_id = 'tnt-secret'`).Scan(&privateKey, &webhookSecret); err != nil {
		t.Fatalf("read app config: %v", err)
	}
	stored := map[string]string{"storage": storageSecret, "privateKey": privateKey, "webhookSecret": webhookSecret}
	want := map[string]string{"storage": "sk-plain", "privateKey": pem, "webhookSecret": "whs-plain"}
	for name, ciphertext := range stored {
		if !strings.HasPrefix(ciphertext, secretCiphertextPrefix) {
			t.Fatalf("%s must be ciphertext after migration, got %q", name, ciphertext)
		}
		plaintext, err := secrets.Decrypt(ciphertext)
		if err != nil || plaintext != want[name] {
			t.Fatalf("%s decrypts to %q (err %v), want %q", name, plaintext, err, want[name])
		}
	}

	// 再执行一次转换，已经是密文的值保持不变。
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := encryptPlainSecrets(ctx, tx, secrets); err != nil {
		t.Fatalf("rerun encryption: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	var again string
	if err := pool.QueryRow(ctx, `select secret_access_key_encrypted from storage_configurations where id = 'storage-secret'`).Scan(&again); err != nil || again != storageSecret {
		t.Fatalf("rerun must not re-encrypt, got %q (err %v)", again, err)
	}

	tenantCtx := domain.WithTenant(ctx, "tnt-secret")
	credentials, err := NewStorageRepository(pool, secrets).GetStorageCredentials(tenantCtx, "storage-secret")
	if err != nil || credentials.SecretAccessKey != "sk-plain" || credentials.AccessKeyID != "ak" {
		t.Fatalf("storage credentials after migration: %+v err=%v", credentials, err)
	}
	config, err := NewCodeSourceRepository(pool, secrets).GetCodeSourceAppConfig(tenantCtx, domain.CodeSourceProviderGitHub)
	if err != nil || config.PrivateKey != pem || config.WebhookSecret != "whs-plain" {
		t.Fatalf("app config after migration: %+v err=%v", config, err)
	}
}

// 新写入的 Secret Access Key 和 GitHub App 密钥只以密文落库，仓储读出原值。
func TestIntegrationRepositoriesStoreSecretsEncrypted(t *testing.T) {
	pool := newIntegrationPool(t)
	tenantID, userID := newIntegrationTenant(t, pool)
	ctx := domain.WithTenant(context.Background(), tenantID)
	secrets := integrationSecrets(t)

	storage := NewStorageRepository(pool, secrets)
	created, err := storage.CreateStorageConfiguration(ctx, domain.StorageConfigurationInput{
		Name:            "fds",
		Adapter:         domain.StorageAdapterS3,
		Bucket:          "forge-test",
		Endpoint:        "https://s3.example.com",
		Region:          "us-east-1",
		OwnerUserID:     userID,
		AccessKeyID:     "ak",
		SecretAccessKey: "sk-new",
		Status:          domain.StorageStatusHealthy,
	})
	if err != nil {
		t.Fatalf("create storage configuration: %v", err)
	}
	var storageSecret string
	if err := pool.QueryRow(ctx, `select secret_access_key_encrypted from storage_configurations where id = $1`, created.ID).Scan(&storageSecret); err != nil {
		t.Fatalf("read storage secret: %v", err)
	}
	if !strings.HasPrefix(storageSecret, secretCiphertextPrefix) || strings.Contains(storageSecret, "sk-new") {
		t.Fatalf("expected ciphertext stored, got %q", storageSecret)
	}
	credentials, err := storage.GetStorageCredentials(ctx, created.ID)
	if err != nil || credentials.SecretAccessKey != "sk-new" {
		t.Fatalf("expected decrypted credentials, got %+v err=%v", credentials, err)
	}

	codeSources := NewCodeSourceRepository(pool, secrets)
	saved, err := codeSources.UpsertCodeSourceAppConfig(ctx, domain.CodeSourceAppConfig{
		Provider:      domain.CodeSourceProviderGitHub,
		AppID:         "1",
		AppSlug:       "forge",
		PrivateKey:    "pem-new",
		WebhookSecret: "whs-new",
	})
	if err != nil || saved.PrivateKey != "pem-new" || saved.WebhookSecret != "whs-new" {
		t.Fatalf("upsert app config: %+v err=%v", saved, err)
	}
	var privateKey, webhookSecret string
	if err := pool.QueryRow(ctx, `select private_key_encrypted, webhook_secret_encrypted from code_source_app_configs where tenant_id = $1`, tenantID).Scan(&privateKey, &webhookSecret); err != nil {
		t.Fatalf("read app config: %v", err)
	}
	if !strings.HasPrefix(privateKey, secretCiphertextPrefix) || !strings.HasPrefix(webhookSecret, secretCiphertextPrefix) {
		t.Fatalf("expected ciphertext stored, got %q / %q", privateKey, webhookSecret)
	}
}
