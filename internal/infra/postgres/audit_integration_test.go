package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"forge-server/internal/domain"
)

// 审计日志按租户隔离，筛选条件和成功/失败结果生效，过期清理只删早于时间点的记录。
func TestIntegrationAuditLogs(t *testing.T) {
	pool := newIntegrationPool(t)
	repository := NewAuditRepository(pool)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tenantA, tenantB := "tnt-audit-a-"+suffix, "tnt-audit-b-"+suffix
	ctxA := domain.WithTenant(context.Background(), tenantA)
	ctxB := domain.WithTenant(context.Background(), tenantB)

	insert := func(tenantID string, action string, resourceID string, status int) {
		t.Helper()
		if err := repository.InsertAuditLog(integrationCtx(), domain.AuditLog{
			TenantID: tenantID, ActorUserID: "ou-" + suffix, ActorName: "测试", Action: action, ResourceType: "storage", ResourceID: resourceID,
			Method: "PATCH", Path: "/api/v1/storage/configurations/" + resourceID, Route: "/storage/configurations/:id",
			Params: map[string]string{"id": resourceID}, Request: json.RawMessage(`{"secretAccessKey":"******"}`), Status: status,
		}); err != nil {
			t.Fatalf("insert audit log: %v", err)
		}
	}
	insert(tenantA, "storage.update", "s-1", 200)
	insert(tenantA, "storage.delete", "s-1", 403)
	insert(tenantA, "storage.update", "s-2", 200)
	insert(tenantB, "storage.update", "s-9", 200)

	all := domain.AuditLogFilters{Pagination: domain.Pagination{Page: 1, PageSize: 20}}
	logs, total, err := repository.ListAuditLogs(ctxA, all)
	if err != nil {
		t.Fatalf("list tenant A: %v", err)
	}
	if total != 3 || len(logs) != 3 || logs[0].ResourceID != "s-2" {
		t.Fatalf("expected 3 logs newest first in tenant A, got total=%d %+v", total, logs)
	}
	if logs[0].Params["id"] != "s-2" || string(logs[0].Request) != `{"secretAccessKey": "******"}` {
		t.Fatalf("params and request must round-trip, got %+v %s", logs[0].Params, logs[0].Request)
	}

	failed := all
	failed.Result = domain.AuditResultFailure
	if logs, total, err = repository.ListAuditLogs(ctxA, failed); err != nil || total != 1 || logs[0].Action != "storage.delete" {
		t.Fatalf("failure filter: total=%d err=%v %+v", total, err, logs)
	}
	byResource := all
	byResource.ResourceID, byResource.Result = "s-1", domain.AuditResultSuccess
	if _, total, err = repository.ListAuditLogs(ctxA, byResource); err != nil || total != 1 {
		t.Fatalf("resource + success filter: total=%d err=%v", total, err)
	}

	if _, err := repository.GetAuditLog(ctxB, logs[0].ID); !errors.Is(err, domain.ErrAuditLogNotFound) {
		t.Fatalf("tenant B must not read tenant A's log, got %v", err)
	}
	if got, err := repository.GetAuditLog(ctxA, logs[0].ID); err != nil || got.TenantID != tenantA {
		t.Fatalf("get in own tenant: %+v %v", got, err)
	}

	if _, err := pool.Exec(integrationCtx(), `update audit_logs set created_at = now() - interval '400 days' where tenant_id = $1 and resource_id = 's-2'`, tenantA); err != nil {
		t.Fatalf("age log: %v", err)
	}
	deleted, err := repository.DeleteAuditLogsBefore(integrationCtx(), time.Now().AddDate(0, 0, -domain.AuditLogRetentionDays))
	if err != nil || deleted < 1 {
		t.Fatalf("delete expired: deleted=%d err=%v", deleted, err)
	}
	if _, total, err = repository.ListAuditLogs(ctxA, all); err != nil || total != 2 {
		t.Fatalf("expected 2 logs after cleanup, got %d %v", total, err)
	}
}
