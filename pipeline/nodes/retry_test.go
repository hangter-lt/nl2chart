package nodes

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestWithRetrySuccessFirstAttempt 验证首次调用即成功时只尝试一次
func TestWithRetrySuccessFirstAttempt(t *testing.T) {
	calls := 0
	out, attempts, err := withRetry(context.Background(), 3, 0, func(ctx context.Context, lastErr error) (int, error) {
		calls++
		return 42, nil
	})
	if err != nil {
		t.Fatalf("withRetry: %v", err)
	}
	if out != 42 {
		t.Errorf("out = %d, want 42", out)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

// TestWithRetrySuccessAfterFailures 验证失败若干次后成功，且上次错误会被传入
func TestWithRetrySuccessAfterFailures(t *testing.T) {
	calls := 0
	var seen []string
	out, attempts, err := withRetry(context.Background(), 3, 0, func(ctx context.Context, lastErr error) (int, error) {
		calls++
		if lastErr != nil {
			seen = append(seen, lastErr.Error())
		}
		if calls < 3 {
			return 0, fmt.Errorf("attempt %d failed", calls)
		}
		return 7, nil
	})
	if err != nil {
		t.Fatalf("withRetry: %v", err)
	}
	if out != 7 {
		t.Errorf("out = %d, want 7", out)
	}
	if attempts != 3 {
		t.Errorf("attempts = %d, want 3", attempts)
	}
	want := []string{"attempt 1 failed", "attempt 2 failed"}
	if len(seen) != len(want) {
		t.Fatalf("seen errors = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Errorf("seen[%d] = %q, want %q", i, seen[i], want[i])
		}
	}
}

// TestWithRetryExhausted 验证始终失败时返回最后一次错误与实际尝试次数
func TestWithRetryExhausted(t *testing.T) {
	calls := 0
	_, attempts, err := withRetry(context.Background(), 2, 0, func(ctx context.Context, lastErr error) (int, error) {
		calls++
		return 0, errors.New("boom")
	})
	if err == nil || err.Error() != "boom" {
		t.Errorf("err = %v, want boom", err)
	}
	if attempts != 3 {
		t.Errorf("attempts = %d, want 3", attempts)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
}

// TestWithRetryNegativeMaxAttempts 验证负数重试次数按 0 处理（仅尝试一次）
func TestWithRetryNegativeMaxAttempts(t *testing.T) {
	calls := 0
	_, attempts, err := withRetry(context.Background(), -1, 0, func(ctx context.Context, lastErr error) (int, error) {
		calls++
		return 0, errors.New("x")
	})
	if err == nil {
		t.Fatal("withRetry should fail, got nil error")
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

// TestWithRetryContextCanceled 验证退避等待期间 ctx 被取消时立即返回
func TestWithRetryContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	out, attempts, err := withRetry(ctx, 5, time.Hour, func(ctx context.Context, lastErr error) (int, error) {
		return 0, errors.New("x")
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	if out != 0 {
		t.Errorf("out = %d, want zero value", out)
	}
}

// TestWithRetryBackoffActuallyWaits 验证重试之间确实等待了 backoff 时长
func TestWithRetryBackoffActuallyWaits(t *testing.T) {
	calls := 0
	start := time.Now()
	_, _, err := withRetry(context.Background(), 1, 50*time.Millisecond, func(ctx context.Context, lastErr error) (int, error) {
		calls++
		return 0, errors.New("x")
	})
	if err == nil {
		t.Fatal("withRetry should fail, got nil error")
	}
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond {
		t.Errorf("elapsed = %v, want at least one backoff wait", elapsed)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}
