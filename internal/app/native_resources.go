package app

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type launchdResourceLimits struct {
	Soft map[string]int64 `json:"soft,omitempty"`
	Hard map[string]int64 `json:"hard,omitempty"`
}

func (limits launchdResourceLimits) empty() bool {
	return len(limits.Soft) == 0 && len(limits.Hard) == 0
}

func (limits launchdResourceLimits) validate() error {
	for key, soft := range limits.Soft {
		if hard, ok := limits.Hard[key]; ok && soft > hard {
			return fmt.Errorf("launchd soft resource limit %s exceeds its hard limit", key)
		}
	}
	return nil
}

func nativePropertiesTable(platform, table string) string {
	switch platform + "." + table {
	case "linux.properties":
		return "systemd"
	case "windows.properties":
		return "job_object"
	case "macos.properties.soft_resource_limits":
		return "launchd.soft_resource_limits"
	case "macos.properties.hard_resource_limits":
		return "launchd.hard_resource_limits"
	}
	return ""
}

func setNativeDeclarationValue(service *serviceDeclaration, table, key, raw string) error {
	if table == "systemd" {
		if hasProperty(service.Properties, key) {
			return fmt.Errorf("systemd property %s is set more than once", key)
		}
		var values []string
		if strings.HasPrefix(raw, "[") {
			if err := json.Unmarshal([]byte(raw), &values); err != nil || len(values) == 0 {
				return fmt.Errorf("systemd property %s must be a nonempty array of double-quoted strings", key)
			}
		} else {
			value, err := strconv.Unquote(raw)
			if err != nil || !strings.HasPrefix(raw, "\"") {
				return fmt.Errorf("systemd property %s must be a double-quoted string", key)
			}
			values = []string{value}
		}
		for _, value := range values {
			property := key + "=" + value
			if err := validateServiceProperty(property); err != nil {
				return err
			}
			service.Properties = append(service.Properties, property)
		}
		return nil
	}
	if table == "job_object" {
		if key != "cpu_rate" {
			return fmt.Errorf("unknown Job Object key %q", key)
		}
		rate, err := strconv.ParseUint(raw, 10, 32)
		if err != nil || rate == 0 || rate > 10000 {
			return fmt.Errorf("cpu_rate for a Job Object must be an integer from 1 to 10000")
		}
		if service.WindowsJobCPURate != 0 {
			return fmt.Errorf("cpu_rate for a Job Object is set more than once")
		}
		service.WindowsJobCPURate = uint32(rate)
		return nil
	}

	switch key {
	case "Core", "CPU", "Data", "FileSize", "MemoryLock", "NumberOfFiles", "NumberOfProcesses", "ResidentSetSize", "Stack":
	default:
		return fmt.Errorf("unknown launchd resource limit %q", key)
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return fmt.Errorf("launchd resource limit %s must be a nonnegative integer", key)
	}
	limits := &service.MacOSResourceLimits.Hard
	if table == "launchd.soft_resource_limits" {
		limits = &service.MacOSResourceLimits.Soft
	}
	if *limits == nil {
		*limits = make(map[string]int64)
	}
	if _, exists := (*limits)[key]; exists {
		return fmt.Errorf("launchd resource limit %s is set more than once in %s", key, table)
	}
	(*limits)[key] = value
	return nil
}
