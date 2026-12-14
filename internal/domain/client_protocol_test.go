package domain

import (
	"strings"
	"testing"
)

func TestClientContextNormalizeAndSubjectKey(t *testing.T) {
	client, ok := ClientContext{UserID: " 1001 ", DeviceID: " d-1 ", AppVersion: "5.10.0", OSVersion: "Android 14"}.Normalize()
	if !ok || client.UserID != "1001" || client.DeviceID != "d-1" || client.SubjectKey() != "1001" {
		t.Fatalf("unexpected normalized client: %+v %v", client, ok)
	}
	if key := (ClientContext{DeviceID: "d-1"}).SubjectKey(); key != "device:d-1" {
		t.Fatalf("device subject key must be prefixed, got %q", key)
	}
	if key := (ClientContext{}).SubjectKey(); key != "" {
		t.Fatalf("anonymous client must have no subject key, got %q", key)
	}
	for _, invalid := range []ClientContext{
		{UserID: strings.Repeat("u", MaxClientUserIDLength+1)},
		{DeviceID: strings.Repeat("d", MaxClientDeviceIDLength+1)},
		{AppVersion: strings.Repeat("1", MaxClientAppVersionLength+1)},
		{OSVersion: "iOS\n17"},
	} {
		if _, ok := invalid.Normalize(); ok {
			t.Fatalf("expected %+v to be rejected", invalid)
		}
	}
}
