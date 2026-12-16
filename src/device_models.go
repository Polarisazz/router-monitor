package main

import (
	"encoding/binary"
	"net"
	"regexp"
	"strings"
)

const (
	modelSourceMDNS     = "mdns"
	modelSourceHostname = "hostname"
)

type deviceModelRecord struct {
	Model   string
	ModelID string
	Source  string
	MAC     string
	SeenAt  int64
}

type deviceModelObservation struct {
	IP      string
	MAC     string
	Model   string
	ModelID string
	Source  string
}

var miioModelNames = map[string]string{
	"cuco.plug.v3":            "米家智能插座3",
	"chuangmi.camera.039a01":  "小米智能摄像机2 云台版",
	"xiaomi.wifispeaker.lx06": "小爱音箱Pro",
}

var hostnameModelAliases = map[string]string{
	"miaisoundbox-lx06":      "xiaomi.wifispeaker.lx06",
	"chuangmi_camera_039a01": "chuangmi.camera.039a01",
	"chuangmi-camera-039a01": "chuangmi.camera.039a01",
	"cuco-plug-v3":           "cuco.plug.v3",
	"cuco_plug_v3":           "cuco.plug.v3",
}

var (
	miioHostnamePattern = regexp.MustCompile(`^(xiaomi|chuangmi|cuco|yeelink|lumi|mijia|zhimi|dmaker|qmi|aqara|roborock|dreame|viomi)[._-]([a-z0-9][a-z0-9._-]*)$`)
	xiaomiPhonePattern  = regexp.MustCompile(`^xiaomi[-_ ]?(\d{1,2}(?:[-_ ]?(?:pro|ultra|max))?)$`)
	miPhonePattern      = regexp.MustCompile(`^mi[-_ ]?(\d{1,2}(?:[-_ ]?(?:pro|ultra|max))?)$`)
	mixPhonePattern     = regexp.MustCompile(`^mix[-_ ]?(\d+[a-z]*)$`)
	redmiPattern        = regexp.MustCompile(`^redmi[-_ ]?(.+)$`)
	pocoPattern         = regexp.MustCompile(`^poco[-_ ]?(.+)$`)
	y7000Pattern        = regexp.MustCompile(`^y7000p[-_ ]?(20\d{2})$`)
	hostnameSuffix      = regexp.MustCompile(`(?i)[_-](?:mibt|miio)[0-9a-z]+$`)
	miioServiceSuffix   = regexp.MustCompile(`(?i)[_-]miio[0-9a-z]+$`)
	modelIDPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,95}$`)
	macAddressPattern   = regexp.MustCompile(`^(?:[0-9a-f]{2}:){5}[0-9a-f]{2}$`)
)

func normalizeModelID(raw string) string {
	value := strings.TrimSpace(strings.Trim(raw, `"'`))
	value = strings.TrimSuffix(value, ".")
	if value == "" || len(value) > 96 || strings.ContainsAny(value, "\r\n\t") {
		return ""
	}
	return strings.ToLower(value)
}

func resolveDiscoveredModel(raw string) (string, string, bool) {
	modelID := normalizeModelID(raw)
	if modelID == "" {
		return "", "", false
	}
	if display, ok := miioModelNames[modelID]; ok {
		return display, modelID, true
	}
	display := strings.TrimSpace(strings.Trim(raw, `"'`))
	display = strings.TrimSuffix(display, ".")
	if display == "" {
		return "", "", false
	}
	return display, modelID, true
}

func modelFromHostname(hostname string) (string, string, bool) {
	host := strings.TrimSpace(strings.TrimSuffix(hostname, "."))
	if host == "" {
		return "", "", false
	}
	base := hostnameSuffix.ReplaceAllString(host, "")
	lowerBase := strings.ToLower(base)
	if alias, ok := hostnameModelAliases[lowerBase]; ok {
		display, modelID, found := resolveDiscoveredModel(alias)
		return display, modelID, found
	}
	if match := y7000Pattern.FindStringSubmatch(lowerBase); len(match) > 1 {
		return "拯救者 Y7000P " + match[1], "", true
	}
	if match := mixPhonePattern.FindStringSubmatch(lowerBase); len(match) > 1 {
		return "Xiaomi MIX " + strings.ToUpper(match[1]), "", true
	}
	if match := xiaomiPhonePattern.FindStringSubmatch(lowerBase); len(match) > 1 {
		return "Xiaomi " + humanizeHostModel(match[1]), "", true
	}
	if match := miPhonePattern.FindStringSubmatch(lowerBase); len(match) > 1 {
		return "Xiaomi " + humanizeHostModel(match[1]), "", true
	}
	if match := redmiPattern.FindStringSubmatch(lowerBase); len(match) > 1 && containsDigit(match[1]) {
		return "Redmi " + humanizeHostModel(match[1]), "", true
	}
	if match := pocoPattern.FindStringSubmatch(lowerBase); len(match) > 1 && containsDigit(match[1]) {
		return "POCO " + humanizeHostModel(match[1]), "", true
	}
	if miioHostnamePattern.MatchString(lowerBase) {
		modelID := strings.NewReplacer("_", ".", "-", ".").Replace(lowerBase)
		display, normalized, found := resolveDiscoveredModel(modelID)
		if found && normalized != "" && strings.ContainsAny(normalized, "._") {
			if _, known := miioModelNames[normalized]; known || strings.ContainsAny(normalized, "0123456789") {
				return display, normalized, true
			}
		}
	}
	return "", "", false
}

func humanizeHostModel(value string) string {
	value = strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(value))
	parts := strings.Fields(value)
	for i := range parts {
		if parts[i] == "" {
			continue
		}
		parts[i] = strings.ToUpper(parts[i][:1]) + strings.ToLower(parts[i][1:])
	}
	return strings.Join(parts, " ")
}

func containsDigit(value string) bool {
	return strings.ContainsAny(value, "0123456789")
}

func chooseDeviceModel(device Device, byIP, byMAC map[string]deviceModelRecord) (string, string, string, bool) {
	var candidates []deviceModelRecord
	if mac := strings.ToLower(strings.TrimSpace(device.MAC)); mac != "" {
		if record, ok := byMAC[mac]; ok {
			candidates = append(candidates, record)
		}
	}
	if record, ok := byIP[strings.TrimSpace(device.IP)]; ok {
		if record.MAC == "" || device.MAC == "" || strings.EqualFold(record.MAC, device.MAC) {
			candidates = append(candidates, record)
		}
	}
	bestRank := -1
	var best deviceModelRecord
	for _, candidate := range candidates {
		rank := 1
		if candidate.Source == modelSourceMDNS {
			rank = 3
		}
		if candidate.Model != "" && rank > bestRank {
			best = candidate
			bestRank = rank
		}
	}
	if bestRank >= 0 {
		return best.Model, best.ModelID, best.Source, true
	}
	return "", "", "", false
}

func applyDeviceModels(summary *DeviceSummary, byIP, byMAC map[string]deviceModelRecord) {
	if summary == nil {
		return
	}
	for i := range summary.Devices {
		device := &summary.Devices[i]
		if display, modelID, source, ok := chooseDeviceModel(*device, byIP, byMAC); ok {
			device.Model = display
			device.ModelID = modelID
			device.ModelSource = source
			continue
		}
		if display, modelID, ok := modelFromHostname(device.Hostname); ok {
			device.Model = display
			device.ModelID = modelID
			device.ModelSource = modelSourceHostname
		}
	}
}

func buildMDNSQuery(service string) []byte {
	packet := make([]byte, 12)
	binary.BigEndian.PutUint16(packet[4:6], 1)
	for _, label := range strings.Split(strings.TrimSuffix(service, "."), ".") {
		if label == "" || len(label) > 63 {
			continue
		}
		packet = append(packet, byte(len(label)))
		packet = append(packet, label...)
	}
	packet = append(packet, 0, 0, 12, 0, 1)
	return packet
}

func parseMDNSResponse(packet []byte, srcIP net.IP) []deviceModelObservation {
	if len(packet) < 12 || binary.BigEndian.Uint16(packet[2:4])&0x8000 == 0 {
		return nil
	}
	questions := int(binary.BigEndian.Uint16(packet[4:6]))
	records := int(binary.BigEndian.Uint16(packet[6:8])) +
		int(binary.BigEndian.Uint16(packet[8:10])) +
		int(binary.BigEndian.Uint16(packet[10:12]))
	offset := 12
	for i := 0; i < questions; i++ {
		_, next, ok := readDNSName(packet, offset)
		if !ok || next+4 > len(packet) {
			return nil
		}
		offset = next + 4
	}

	var models []string
	var txtModel string
	mac := ""
	var ipv4s []string
	for i := 0; i < records; i++ {
		owner, next, ok := readDNSName(packet, offset)
		if !ok || next+10 > len(packet) {
			break
		}
		recordType := binary.BigEndian.Uint16(packet[next : next+2])
		dataLen := int(binary.BigEndian.Uint16(packet[next+8 : next+10]))
		dataStart := next + 10
		dataEnd := dataStart + dataLen
		if dataEnd > len(packet) {
			break
		}
		offset = dataEnd
		switch recordType {
		case 1:
			if dataLen == 4 {
				ip := net.IPv4(packet[dataStart], packet[dataStart+1], packet[dataStart+2], packet[dataStart+3])
				if ip.IsPrivate() {
					ipv4s = append(ipv4s, ip.String())
				}
			}
		case 12:
			if isMiioServiceName(owner) {
				if target, _, ok := readDNSName(packet, dataStart); ok {
					if model := modelFromMiDNSService(target); model != "" {
						models = append(models, model)
					}
				}
			}
		case 16:
			if isMiioServiceName(owner) {
				fields := parseMDNSTXT(packet[dataStart:dataEnd])
				if value := firstTXTValue(fields, "model", "modelname", "md", "product", "ty"); value != "" {
					txtModel = value
				}
				if value := firstTXTValue(fields, "mac", "device_mac"); value != "" {
					value = strings.ToLower(strings.TrimSpace(value))
					if macAddressPattern.MatchString(value) {
						mac = value
					}
				}
			}
		}
	}

	ip := ""
	if len(ipv4s) > 0 {
		ip = ipv4s[0]
	} else if srcIP != nil && srcIP.IsPrivate() {
		ip = srcIP.To4().String()
	}
	if ip == "" {
		return nil
	}
	if txtModel != "" {
		models = append([]string{txtModel}, models...)
	}
	seen := map[string]bool{}
	var out []deviceModelObservation
	for _, rawModel := range models {
		display, modelID, ok := resolveDiscoveredModel(rawModel)
		if !ok || seen[modelID] {
			continue
		}
		seen[modelID] = true
		out = append(out, deviceModelObservation{
			IP: ip, MAC: mac, Model: display, ModelID: modelID, Source: modelSourceMDNS,
		})
	}
	return out
}

func isMiioServiceName(name string) bool {
	value := strings.ToLower(strings.TrimSuffix(name, "."))
	return value == "_miio._udp.local" || strings.HasSuffix(value, "._miio._udp.local")
}

func modelFromMiDNSService(name string) string {
	value := strings.TrimSuffix(name, ".")
	if index := strings.IndexByte(value, '.'); index > 0 {
		value = value[:index]
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || strings.HasPrefix(value, "_") {
		return ""
	}
	value = miioServiceSuffix.ReplaceAllString(value, "")
	value = strings.ReplaceAll(value, "-", ".")
	if !modelIDPattern.MatchString(value) || !strings.ContainsAny(value, "._") {
		return ""
	}
	return value
}

func parseMDNSTXT(data []byte) map[string]string {
	out := map[string]string{}
	for offset := 0; offset < len(data); {
		length := int(data[offset])
		offset++
		if length == 0 {
			continue
		}
		if offset+length > len(data) {
			break
		}
		item := string(data[offset : offset+length])
		offset += length
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		out[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
	}
	return out
}

func firstTXTValue(fields map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := fields[key]; value != "" {
			return value
		}
	}
	return ""
}

func readDNSName(packet []byte, offset int) (string, int, bool) {
	if offset < 0 || offset >= len(packet) {
		return "", offset, false
	}
	labels := []string{}
	next := offset
	jumped := false
	jumps := 0
	for {
		if offset >= len(packet) {
			return "", offset, false
		}
		length := int(packet[offset])
		switch length & 0xc0 {
		case 0xc0:
			if offset+1 >= len(packet) {
				return "", offset, false
			}
			pointer := (length&0x3f)<<8 | int(packet[offset+1])
			if !jumped {
				next = offset + 2
				jumped = true
			}
			offset = pointer
			jumps++
			if jumps > 32 {
				return "", offset, false
			}
		case 0x00:
			offset++
			if length == 0 {
				if !jumped {
					next = offset
				}
				return strings.Join(labels, "."), next, true
			}
			if offset+length > len(packet) {
				return "", offset, false
			}
			labels = append(labels, decodeDNSLabel(packet[offset:offset+length]))
			offset += length
			if !jumped {
				next = offset
			}
		default:
			return "", offset, false
		}
	}
}

func decodeDNSLabel(data []byte) string {
	var out strings.Builder
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' || i+1 >= len(data) {
			out.WriteByte(data[i])
			continue
		}
		if i+3 < len(data) && data[i+1] >= '0' && data[i+1] <= '9' &&
			data[i+2] >= '0' && data[i+2] <= '9' &&
			data[i+3] >= '0' && data[i+3] <= '9' {
			value := int(data[i+1]-'0')*100 + int(data[i+2]-'0')*10 + int(data[i+3]-'0')
			if value <= 255 {
				out.WriteByte(byte(value))
				i += 3
				continue
			}
		}
		i++
		out.WriteByte(data[i])
	}
	return out.String()
}
