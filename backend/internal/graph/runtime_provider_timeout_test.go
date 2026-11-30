package graph

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAProviderRequestCannotHangForever(t *testing.T) {
	t.Setenv("GRAPH_PROVIDER_REQUEST_TIMEOUT", "20ms")
	ctx, cancel := providerRequestContext(context.Background())
	defer cancel()
	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatalf("provider request context ended with %v", ctx.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("provider request context has no deadline")
	}
}

func TestAProviderRequestTimeoutFallsBackToTheDefault(t *testing.T) {
	t.Setenv("GRAPH_PROVIDER_REQUEST_TIMEOUT", "not-a-duration")
	if timeout := providerRequestTimeout(); timeout != 10*time.Minute {
		t.Fatalf("invalid timeout selected %s", timeout)
	}
}
