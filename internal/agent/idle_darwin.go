package agent

import (
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

var idlePattern = regexp.MustCompile(`"HIDIdleTime"\s*=\s*([0-9]+)`)

// InputIdle returns zero on read errors so this node stays out of the pool.
func InputIdle() time.Duration {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-r", "-c", "IOHIDSystem", "-d", "1").Output()
	if err != nil {
		return 0
	}
	return parseIdle(output)
}

func parseIdle(output []byte) time.Duration {
	m := idlePattern.FindSubmatch(output)
	if len(m) != 2 {
		return 0
	}
	ns, err := strconv.ParseInt(string(m[1]), 10, 64)
	if err != nil {
		return 0
	}
	return time.Duration(ns)
}
