//go:build !windows && !darwin

package agent

import "time"

func InputIdle() time.Duration { return 0 }
