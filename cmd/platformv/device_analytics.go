// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"blustone-platformv/internal/deviceanalytics"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

func deviceAnalyticsRuntime() (*deviceanalytics.Collector, error) {
	enabled := os.Getenv("DEVICE_ANALYTICS_ENABLED")
	if enabled != "true" && enabled != "false" && enabled != "" {
		return nil, errors.New("invalid device analytics switch")
	}
	collectionDir := env("DEVICE_ANALYTICS_COLLECTION_DIR", "/device-analytics/collection")
	if enabled != "true" {
		if _, e := os.Stat(filepath.Join(collectionDir, "collection.db")); errors.Is(e, os.ErrNotExist) {
			return nil, nil
		} else if e != nil {
			return nil, e
		}
	}
	minimum, e := strconv.Atoi(env("DEVICE_ANALYTICS_MINIMUM", "20"))
	if e != nil {
		return nil, e
	}
	c, e := deviceanalytics.Open(collectionDir, env("DEVICE_ANALYTICS_KEY_DIR", "/device-analytics/keys"), env("DEVICE_ANALYTICS_REPORT_DIR", "/device-analytics/reports"), deviceanalytics.Config{Period: env("DEVICE_ANALYTICS_PERIOD", "month"), Minimum: minimum})
	if e != nil {
		return nil, e
	}
	if enabled != "true" {
		if e = c.Discard(context.Background()); e != nil {
			c.Close()
			return nil, e
		}
	}
	return c, nil
}

func deviceAnalyticsRuntimeForMode(mode executionMode) (*deviceanalytics.Collector, error) {
	if !mode.api {
		return nil, nil
	}
	return deviceAnalyticsRuntime()
}
func workerConcurrency() (int, error) {
	n, e := strconv.Atoi(env("PLAYER_WORKER_CONCURRENCY", "1"))
	if e != nil || n < 1 || n > 3 {
		return 0, errors.New("invalid player concurrency")
	}
	return n, nil
}
