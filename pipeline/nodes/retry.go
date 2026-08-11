package nodes

import (
	"context"
	"time"
)

// withRetry 以「首次执行 + maxAttempts 次重试」的方式调用 fn，每次重试前
// 固定等待 backoff 时长。fn 的 lastErr 参数会携带上一次失败的错误，便于
// 调用方修正输入后重试。返回最后一次成功的结果、实际尝试次数（含首次）
// 与最终错误；等待期间若 ctx 被取消则立即返回上下文错误。maxAttempts 为
// 负时按 0 处理，即仅尝试一次。
func withRetry[T any](ctx context.Context, maxAttempts int, backoff time.Duration, fn func(ctx context.Context, lastErr error) (T, error)) (T, int, error) {
	if maxAttempts < 0 {
		maxAttempts = 0
	}
	total := maxAttempts + 1
	var zero T
	var lastErr error
	for i := 0; i < total; i++ {
		out, err := fn(ctx, lastErr)
		if err == nil {
			return out, i + 1, nil
		}
		lastErr = err
		if i < total-1 {
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return zero, i + 1, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return zero, total, lastErr
}
