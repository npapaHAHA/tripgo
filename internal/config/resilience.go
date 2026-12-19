package config

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
)

type ResilienceConfig struct {
	Retry                          resilience.RetryConfig
	Breaker                        resilience.BreakerConfig
	RPS                            float64
	Burst                          int
	AttemptTimeout, OutboxInterval time.Duration
	OutboxBatch                    int
}

func loadResilience() (ResilienceConfig, error) {
	var c ResilienceConfig
	for _, setting := range []struct {
		name string
		out  *int
	}{{"PUSH_RETRY_MAX_ATTEMPTS", &c.Retry.MaxAttempts}, {"PUSH_RATE_LIMIT_BURST", &c.Burst}, {"OUTBOX_BATCH_SIZE", &c.OutboxBatch}, {"PUSH_BREAKER_FAILURE_THRESHOLD", &c.Breaker.Failures}, {"PUSH_BREAKER_SUCCESS_THRESHOLD", &c.Breaker.Successes}} {
		value, err := requiredInt32(setting.name)
		if err != nil {
			return c, err
		}
		if value <= 0 {
			return c, fmt.Errorf("%s must be positive", setting.name)
		}
		*setting.out = int(value)
	}
	for _, setting := range []struct {
		name string
		out  *time.Duration
	}{{"PUSH_BACKOFF_INITIAL", &c.Retry.Initial}, {"PUSH_BACKOFF_MAX", &c.Retry.Max}, {"PUSH_ATTEMPT_TIMEOUT", &c.AttemptTimeout}, {"OUTBOX_POLL_INTERVAL", &c.OutboxInterval}, {"PUSH_BREAKER_OPEN_TIMEOUT", &c.Breaker.OpenTimeout}} {
		value, err := requiredDuration(setting.name)
		if err != nil {
			return c, err
		}
		*setting.out = value
	}
	for _, setting := range []struct {
		name string
		out  *float64
	}{{"PUSH_RATE_LIMIT_RPS", &c.RPS}, {"PUSH_BACKOFF_MULTIPLIER", &c.Retry.Multiplier}, {"PUSH_BACKOFF_JITTER", &c.Retry.Jitter}} {
		text, err := requiredString(setting.name)
		if err != nil {
			return c, err
		}
		value, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return c, fmt.Errorf("%s must be a finite number", setting.name)
		}
		*setting.out = value
	}
	if c.Retry.Max < c.Retry.Initial {
		return c, fmt.Errorf("PUSH_BACKOFF_MAX must be at least PUSH_BACKOFF_INITIAL")
	}
	if c.Retry.Multiplier < 1 {
		return c, fmt.Errorf("PUSH_BACKOFF_MULTIPLIER must be at least 1")
	}
	if c.Retry.Jitter < 0 || c.Retry.Jitter > 1 {
		return c, fmt.Errorf("PUSH_BACKOFF_JITTER must be between 0 and 1")
	}
	if c.RPS <= 0 {
		return c, fmt.Errorf("PUSH_RATE_LIMIT_RPS must be positive")
	}
	return c, nil
}
