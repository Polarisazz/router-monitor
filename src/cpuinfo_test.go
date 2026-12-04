package main

import "testing"

func TestParseCPUInfoText(t *testing.T) {
	text := `processor	: 0
model name	: ARMv8 Processor rev 1 (v8l)
CPU part	: 0xd0d

processor	: 1
model name	: ARMv8 Processor rev 1 (v8l)

processor	: 2
model name	: ARMv8 Processor rev 1 (v8l)

processor	: 3
model name	: ARMv8 Processor rev 1 (v8l)
`
	model, cores := parseCPUInfoText(text)
	if cores != 4 {
		t.Fatalf("cores=%d, want 4", cores)
	}
	if model != "ARMv8 Processor rev 1 (v8l)" {
		t.Fatalf("model=%q", model)
	}
}

func TestParseCPUInfoTextFallsBackToProcessorLabel(t *testing.T) {
	text := `Processor	: AArch64 Processor rev 4 (aarch64)
processor	: 0
processor	: 1
processor	: 2
processor	: 3
`
	model, cores := parseCPUInfoText(text)
	if cores != 4 {
		t.Fatalf("cores=%d, want 4", cores)
	}
	if model != "AArch64 Processor rev 4 (aarch64)" {
		t.Fatalf("model=%q", model)
	}
}

func TestCPUModelFromCompatible(t *testing.T) {
	got := cpuModelFromCompatible("xiaomi,rc06\x00qcom,ipq9574-al02-c7\x00")
	if got != "Qualcomm IPQ9574" {
		t.Fatalf("model=%q, want Qualcomm IPQ9574", got)
	}
	if got := cpuModelFromCompatible("mediatek,mt7986a"); got != "MediaTek MT7986A" {
		t.Fatalf("model=%q, want MediaTek MT7986A", got)
	}
}

func TestCleanCPUModelRejectsUnknown(t *testing.T) {
	for _, value := range []string{"", "unknown", "N/A", "-", "0"} {
		if got := cleanCPUModel(value); got != "" {
			t.Fatalf("cleanCPUModel(%q)=%q, want empty", value, got)
		}
	}
}
