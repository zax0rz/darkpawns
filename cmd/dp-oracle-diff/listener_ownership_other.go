//go:build !linux

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

func bootLease(context.Context, time.Duration) (func(), error) {
	return nil, errors.New("listener ownership verification requires Linux /proc")
}

func waitOwnedListener(*process, int, time.Duration) error {
	return errors.New("listener ownership verification requires Linux /proc")
}

func ownedStart(_ context.Context, _ time.Duration, _ []net.Listener, _ []int, _ func() (*process, error)) func() (*process, error) {
	return func() (*process, error) {
		return nil, errors.New("listener ownership verification requires Linux /proc")
	}
}

func reserveOraclePort(ctx context.Context, port int) (net.Listener, error) {
	var listenConfig net.ListenConfig
	return listenConfig.Listen(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
}
