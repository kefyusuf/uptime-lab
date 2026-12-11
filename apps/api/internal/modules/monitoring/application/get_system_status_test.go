package application

import (
	"context"
	"errors"
	"testing"
)

type fakeSystemReadiness struct {
	err   error
	calls int
}

func (fake *fakeSystemReadiness) Check(context.Context) error {
	fake.calls++
	return fake.err
}

func TestGetSystemStatusReady(t *testing.T) {
	readiness := &fakeSystemReadiness{}
	status, err := NewGetSystemStatus(readiness).Execute(context.Background())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !status.Ready() || !status.SchemaCompatible() {
		t.Fatalf("status = %+v, want ready+compatible", status)
	}
	if status.APIVersion() != "0.1.0" {
		t.Fatalf("apiVersion = %q, want 0.1.0", status.APIVersion())
	}
	if readiness.calls != 1 {
		t.Fatalf("readiness calls = %d, want 1", readiness.calls)
	}
}

func TestGetSystemStatusNotReadyIsDataNotError(t *testing.T) {
	readiness := &fakeSystemReadiness{err: errors.New("schema mismatch secret detail")}
	status, err := NewGetSystemStatus(readiness).Execute(context.Background())
	if err != nil {
		t.Fatalf("Execute() error = %v, want nil (degradation is data)", err)
	}
	if status.Ready() || status.SchemaCompatible() {
		t.Fatalf("status = %+v, want not_ready+incompatible", status)
	}
	if status.APIVersion() != "0.1.0" {
		t.Fatalf("apiVersion = %q, want 0.1.0 even when not ready", status.APIVersion())
	}
}

func TestGetSystemStatusNilReadinessAndContext(t *testing.T) {
	status, err := NewGetSystemStatus(nil).Execute(context.Background())
	if err != nil {
		t.Fatalf("Execute(nil readiness) error = %v", err)
	}
	if status.Ready() || status.SchemaCompatible() {
		t.Fatalf("nil-readiness status = %+v, want not ready", status)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewGetSystemStatus(&fakeSystemReadiness{}).Execute(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Execute() error = %v, want context.Canceled", err)
	}
}
