//go:build unit

package service

import (
	"time"

	"github.com/gin-gonic/gin"
)

// SetTextStreamPlaceholderDelayForTest 仅固定当前请求的占位时机，避免心跳与随机占位竞速。
func SetTextStreamPlaceholderDelayForTest(c *gin.Context, delay time.Duration) {
	ensureTextStreamTiming(c, time.Now()).placeholderDelay = delay
}
