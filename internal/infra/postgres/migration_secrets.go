package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// dataMigration 是 SQL 写不了、需要 Go 完成的数据转换，在对应迁移文件的 SQL 之后、同一个事务里执行。
type dataMigration func(ctx context.Context, tx pgx.Tx, secrets SecretBox) error

// dataMigrations 按迁移文件名登记数据转换。迁移只执行一次，转换随迁移一起记录。
var dataMigrations = map[string]dataMigration{
	"000014_encrypt_plain_secrets.sql": encryptPlainSecrets,
}

// encryptedColumns 是 000014 改名后、需要把存量明文加密的列。
var encryptedColumns = []struct{ table, column string }{
	{"storage_configurations", "secret_access_key_encrypted"},
	{"code_source_app_configs", "private_key_encrypted"},
	{"code_source_app_configs", "webhook_secret_encrypted"},
}

// secretCiphertextPrefix 与 secretbox 的密文版本前缀一致，用来跳过已经是密文的值，保证转换可以重复执行。
const secretCiphertextPrefix = "v1:"

func encryptPlainSecrets(ctx context.Context, tx pgx.Tx, secrets SecretBox) error {
	for _, target := range encryptedColumns {
		if err := encryptColumn(ctx, tx, secrets, target.table, target.column); err != nil {
			return err
		}
	}
	return nil
}

func encryptColumn(ctx context.Context, tx pgx.Tx, secrets SecretBox, table string, column string) error {
	// 表名和列名来自上面的固定清单，不是外部输入。
	rows, err := tx.Query(ctx, fmt.Sprintf(`
		select ctid::text, %[2]s from %[1]s
		where %[2]s <> '' and %[2]s not like '%[3]s%%'
		for update
	`, table, column, secretCiphertextPrefix))
	if err != nil {
		return fmt.Errorf("select plain %s.%s: %w", table, column, err)
	}
	type plainRow struct{ ctid, value string }
	var plain []plainRow
	for rows.Next() {
		var row plainRow
		if err := rows.Scan(&row.ctid, &row.value); err != nil {
			rows.Close()
			return fmt.Errorf("scan plain %s.%s: %w", table, column, err)
		}
		plain = append(plain, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read plain %s.%s: %w", table, column, err)
	}

	for _, row := range plain {
		ciphertext, err := secrets.Encrypt(row.value)
		if err != nil {
			return fmt.Errorf("encrypt %s.%s: %w", table, column, err)
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`update %s set %s = $1 where ctid = $2::tid`, table, column), ciphertext, row.ctid); err != nil {
			return fmt.Errorf("update %s.%s: %w", table, column, err)
		}
	}
	return nil
}
