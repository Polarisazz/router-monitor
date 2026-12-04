package main

import (
	"strconv"
	"strings"
)

var cpuModelKeys = map[string]int{
	"model name": 0,
	"cpu model":  1,
	"hardware":   2,
	"model":      3,
	"processor":  4,
}

func parseCPUInfoText(text string) (string, int) {
	model := ""
	modelRank := 1 << 30
	cores := 0
	declaredCores := 0

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		rawValue := strings.TrimSpace(strings.Trim(value, "\x00\"'"))
		value = cleanCPUModel(rawValue)

		if key == "processor" {
			if n, err := strconv.Atoi(rawValue); err == nil && n >= 0 {
				cores++
				continue
			}
		}
		if key == "cpu cores" && declaredCores == 0 {
			if n, err := strconv.Atoi(value); err == nil && n > 0 && n <= 1024 {
				declaredCores = n
			}
		}
		rank, ok := cpuModelKeys[key]
		if !ok || value == "" || rank >= modelRank {
			continue
		}
		if key == "processor" {
			if _, err := strconv.Atoi(value); err == nil {
				continue
			}
		}
		model = value
		modelRank = rank
	}
	if cores == 0 {
		cores = declaredCores
	}
	return model, cores
}

func cleanCPUModel(value string) string {
	value = strings.TrimSpace(strings.Trim(value, "\x00\"'"))
	value = strings.Join(strings.Fields(value), " ")
	switch strings.ToLower(value) {
	case "", "unknown", "n/a", "na", "none", "null", "-", "0":
		return ""
	}
	if _, err := strconv.Atoi(value); err == nil {
		return ""
	}
	return value
}

func cpuModelFromCompatible(text string) string {
	parts := strings.FieldsFunc(text, func(r rune) bool {
		return r == 0 || r == '\n' || r == '\r' || r == '\t'
	})
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if comma := strings.IndexByte(part, ','); comma > 0 {
			vendor := strings.ToLower(strings.TrimSpace(part[:comma]))
			chip := strings.TrimSpace(part[comma+1:])
			if model := socModelName(vendor, chip); model != "" {
				return model
			}
			continue
		}
		if model := socModelFromChip(part); model != "" {
			return model
		}
	}
	return ""
}

func socModelFromChip(chip string) string {
	chip = strings.ToUpper(strings.TrimSpace(chip))
	if i := strings.IndexAny(chip, "-_/"); i >= 0 {
		chip = chip[:i]
	}
	switch {
	case strings.HasPrefix(chip, "IPQ"), strings.HasPrefix(chip, "MSM"),
		strings.HasPrefix(chip, "QCS"), strings.HasPrefix(chip, "QCM"):
		return "Qualcomm " + chip
	case strings.HasPrefix(chip, "MT"):
		return "MediaTek " + chip
	case strings.HasPrefix(chip, "BCM"):
		return "Broadcom " + chip
	case strings.HasPrefix(chip, "RK"):
		return "Rockchip " + chip
	default:
		return ""
	}
}

func socModelName(vendor, chip string) string {
	chip = strings.ToUpper(strings.TrimSpace(chip))
	if i := strings.IndexAny(chip, "-_/"); i >= 0 {
		chip = chip[:i]
	}
	if chip == "" {
		return ""
	}
	switch strings.ToLower(vendor) {
	case "qcom", "qualcomm":
		return "Qualcomm " + chip
	case "mediatek", "mtk":
		return "MediaTek " + chip
	case "brcm", "broadcom":
		return "Broadcom " + chip
	case "rockchip":
		return "Rockchip " + chip
	case "allwinner":
		return "Allwinner " + chip
	case "realtek":
		return "Realtek " + chip
	default:
		return ""
	}
}
