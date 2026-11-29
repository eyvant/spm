package supervisor

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// ParseMemoryLimit returns the byte threshold, or zero when monitoring is off.
func ParseMemoryLimit(value string) (uint64, error) {
	if value == "" || value == "infinity" {
		return 0, nil
	}
	n := 0
	for n < len(value) && value[n] >= '0' && value[n] <= '9' {
		n++
	}
	size, err := strconv.ParseUint(value[:n], 10, 64)
	suffix := value[n:]
	shift := 0
	if suffix != "" {
		if len(suffix) > 1 && suffix[1:] != "B" && suffix[1:] != "iB" {
			return 0, fmt.Errorf("invalid max_memory size %q", value)
		}
		shift = (strings.IndexByte("KMGTPE", suffix[0]) + 1) * 10
	}
	if err != nil || size == 0 || suffix != "" && shift == 0 || size > math.MaxUint64>>shift {
		return 0, fmt.Errorf("invalid max_memory size %q", value)
	}
	return size << shift, nil
}

const memorySampleInterval = 30 * time.Second
