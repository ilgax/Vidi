package main

import (
	"context"
	"errors"
	"sync"
	"testing"
)

type fakePolicyNotificationConnection struct {
	waitErr   error
	listenErr error
	mu        sync.Mutex
	closed    bool
}

func (connection *fakePolicyNotificationConnection) Listen(context.Context) error {
	return connection.listenErr
}

func (connection *fakePolicyNotificationConnection) Wait(context.Context) error {
	return connection.waitErr
}

func (connection *fakePolicyNotificationConnection) Close() {
	connection.mu.Lock()
	connection.closed = true
	connection.mu.Unlock()
}

func TestPolicyListenerReconnectsAfterListenConnectionLoss(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := &fakePolicyNotificationConnection{waitErr: errors.New("connection lost")}
	second := &fakePolicyNotificationConnection{}
	opened := 0
	refreshed := 0
	done := make(chan struct{})
	go func() {
		runPolicyListener(ctx, func(context.Context) (policyNotificationConnection, error) {
			opened++
			switch opened {
			case 1:
				return nil, errors.New("pool unavailable")
			case 2:
				return first, nil
			default:
				return second, nil
			}
		}, func() bool {
			refreshed++
			cancel()
			return true
		}, 0)
		close(done)
	}()
	<-done
	if opened != 3 {
		t.Fatalf("listener open attempts = %d, want recovery after first connection loss", opened)
	}
	if refreshed != 1 {
		t.Fatalf("refresh calls = %d, want one notification refresh", refreshed)
	}
	if !first.closed || !second.closed {
		t.Fatal("listener did not release both notification connections")
	}
}
