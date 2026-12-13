package voicemeeter

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// MaxXMLBytes enforces SEC-01 (8 MiB upper bound).
const MaxXMLBytes = 8 * 1024 * 1024

// VBANRisk describes an active or non-zero VBAN network tag found in an XML file (SEC-03).
type VBANRisk struct {
	Tag           string
	Purpose       string
	SanitizedHost string
	RawStatus     string
	Port          int
}

// XMLPreview holds parsed Banana mixer configuration, SHA-256 hash, and VBAN risks.
type XMLPreview struct {
	SourcePath  string
	SHA256      string
	Strips      [5]StripConfig
	BusGainDB   [5]float64
	OutputA1    string
	OutputType  string
	RecordDir   string
	VBANRisks   []VBANRisk
	MixerParams map[string]float32
}

// LoadAndParseXML reads path with <= 8 MiB limit and parses it in O(N) linear time.
func LoadAndParseXML(path string) (XMLPreview, error) {
	data, err := readXMLBounded(path)
	if err != nil {
		return XMLPreview{}, err
	}
	return ParseXMLBytes(path, data)
}

func readXMLBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open xml %s: %w", path, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, MaxXMLBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read xml %s: %w", path, err)
	}
	if len(data) > MaxXMLBytes {
		return nil, fmt.Errorf("XML 文件过大 (超过上限 %d 字节)", MaxXMLBytes)
	}
	return data, nil
}

// ParseXMLBytes performs O(N) single-pass XML tag/attribute scanning (SEC-01 & SEC-03).
func ParseXMLBytes(sourcePath string, data []byte) (XMLPreview, error) {
	if len(data) > MaxXMLBytes {
		return XMLPreview{}, fmt.Errorf("XML 内容超过上限 %d 字节", MaxXMLBytes)
	}
	sum := sha256.Sum256(data)
	out := XMLPreview{
		SourcePath:  sourcePath,
		SHA256:      hex.EncodeToString(sum[:]),
		MixerParams: make(map[string]float32),
	}
	for i := range out.Strips {
		out.Strips[i].Index = i + 1
	}

	s := string(data)
	// Truncate main mixer scan before <VoiceMeeterBUSEQ so EQ <Bus> tags do not overwrite main bus gain.
	mainEnd := len(s)
	if eqIdx := indexCaseInsensitive(s, "<voicemeeterbuseq"); eqIdx >= 0 {
		mainEnd = eqIdx
	}

	scanTags(s, func(pos int, tag string, attrs map[string]string, innerText string) {
		inMain := pos < mainEnd
		lt := strings.ToLower(tag)

		switch lt {
		case "inputdev":
			if !inMain {
				return
			}
			idx, ok := parseIndex(attrs["index"], 1, 5)
			if !ok {
				return
			}
			st := &out.Strips[idx-1]
			st.DeviceName = normalizeDeviceAttr(attrs["name"])
			st.DriverType = driverCodeToName(attrs["type"])
		case "outputdev":
			if !inMain {
				return
			}
			idx, ok := parseIndex(attrs["index"], 1, 5)
			if !ok || idx != 1 {
				return
			}
			out.OutputA1 = normalizeDeviceAttr(attrs["name"])
			out.OutputType = driverCodeToName(attrs["type"])
		case "recorddirectory":
			if p := strings.TrimSpace(innerText); p != "" {
				out.RecordDir = unescapeXMLAttr(p)
			} else if p := strings.TrimSpace(attrs["path"]); p != "" {
				out.RecordDir = p
			}
		case "strip":
			if !inMain {
				return
			}
			idx, ok := parseIndex(attrs["index"], 1, 5)
			if !ok {
				return
			}
			st := &out.Strips[idx-1]
			if v, has := attrs["mute"]; has {
				st.Mute = parseBoolAttr(v)
				out.MixerParams[fmt.Sprintf("Strip[%d].Mute", idx-1)] = boolFloat(st.Mute)
			}
			if v, has := firstAttr(attrs, "dblevel", "gain"); has {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					st.GainDB = f
					out.MixerParams[fmt.Sprintf("Strip[%d].Gain", idx-1)] = float32(f)
				}
			}
			if v, has := firstAttr(attrs, "panel3dx", "pan_x"); has {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					st.PanX = f
					out.MixerParams[fmt.Sprintf("Strip[%d].Pan_x", idx-1)] = float32(f)
				}
			}
			if v, has := firstAttr(attrs, "panel3dy", "pan_y"); has {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					st.PanY = f
					out.MixerParams[fmt.Sprintf("Strip[%d].Pan_y", idx-1)] = float32(f)
				}
			}
			// Real Banana XML uses busa/busa2/busa3/busb/busb2; keep a1..b2 as fallback.
			for _, bus := range []struct {
				paramName string
				keys      []string
				dst       *bool
			}{
				{"A1", []string{"busa", "a1"}, &st.A1},
				{"A2", []string{"busa2", "a2"}, &st.A2},
				{"A3", []string{"busa3", "a3"}, &st.A3},
				{"B1", []string{"busb", "b1"}, &st.B1},
				{"B2", []string{"busb2", "b2"}, &st.B2},
			} {
				if v, has := firstAttr(attrs, bus.keys...); has {
					*bus.dst = parseBoolAttr(v)
					out.MixerParams[fmt.Sprintf("Strip[%d].%s", idx-1, bus.paramName)] = boolFloat(*bus.dst)
				}
			}
		case "bus":
			if !inMain {
				return
			}
			idx, ok := parseIndex(attrs["index"], 1, 5)
			if !ok {
				return
			}
			if v, has := firstAttr(attrs, "dblevel", "gain"); has {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					out.BusGainDB[idx-1] = f
					out.MixerParams[fmt.Sprintf("Bus[%d].Gain", idx-1)] = float32(f)
				}
			}
		case "vban", "vbanstreamout", "vbanstreamin", "vbancommandin", "vbandatain", "vbandataout", "vbanframeout":
			rawStatus := strings.TrimSpace(attrs["status"])
			if rawStatus != "" && rawStatus != "0" {
				port, _ := strconv.Atoi(strings.TrimSpace(attrs["port"]))
				host := attrs["ip"]
				if host == "" {
					host = attrs["host"]
				}
				out.VBANRisks = append(out.VBANRisks, VBANRisk{
					Tag:           tag,
					Purpose:       vbanPurpose(lt),
					SanitizedHost: sanitizeHost(host),
					RawStatus:     sanitizeHost(rawStatus),
					Port:          port,
				})
			}
		}
	})

	if len(out.MixerParams) == 0 {
		return out, errors.New("未在 XML 中检测到有效的 VoiceMeeter 通道参数")
	}
	return out, nil
}

// scanTags walks XML tokens in strictly O(N) time without regex backtracking.
func scanTags(s string, onTag func(pos int, name string, attrs map[string]string, innerText string)) {
	n := len(s)
	i := 0
	for i < n {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			break
		}
		pos := i + lt
		i = pos + 1
		if i >= n {
			break
		}
		if strings.HasPrefix(s[i:], "!--") {
			end := strings.Index(s[i+3:], "-->")
			if end < 0 {
				break
			}
			i += 3 + end + 3
			continue
		}
		if s[i] == '?' || s[i] == '!' || s[i] == '/' {
			gt := strings.IndexByte(s[i:], '>')
			if gt < 0 {
				break
			}
			i += gt + 1
			continue
		}

		nameStart := i
		for i < n && !isXMLSpace(s[i]) && s[i] != '>' && s[i] != '/' {
			i++
		}
		tagName := s[nameStart:i]
		if tagName == "" {
			continue
		}

		selfClosing := false
		attrs := make(map[string]string)
		for i < n {
			for i < n && isXMLSpace(s[i]) {
				i++
			}
			if i >= n {
				break
			}
			if s[i] == '>' {
				i++
				break
			}
			if s[i] == '/' {
				selfClosing = true
				i++
				if i < n && s[i] == '>' {
					i++
				}
				break
			}

			kStart := i
			for i < n && !isXMLSpace(s[i]) && s[i] != '=' && s[i] != '>' && s[i] != '/' {
				i++
			}
			key := strings.ToLower(s[kStart:i])
			for i < n && isXMLSpace(s[i]) {
				i++
			}
			val := ""
			if i < n && s[i] == '=' {
				i++
				for i < n && isXMLSpace(s[i]) {
					i++
				}
				if i < n && (s[i] == '"' || s[i] == '\'') {
					quote := s[i]
					i++
					vStart := i
					for i < n && s[i] != quote {
						i++
					}
					val = unescapeXMLAttr(s[vStart:i])
					if i < n && s[i] == quote {
						i++
					}
				} else {
					vStart := i
					for i < n && !isXMLSpace(s[i]) && s[i] != '>' {
						i++
					}
					val = s[vStart:i]
				}
			}
			if key != "" {
				// Prevent duplicate attributes (e.g. status="1" status="0") from hiding an active VBAN flag.
				if key == "status" {
					if prev, exists := attrs[key]; exists {
						prevTrim := strings.TrimSpace(prev)
						valTrim := strings.TrimSpace(val)
						if prevTrim != "" && prevTrim != "0" && (valTrim == "" || valTrim == "0") {
							continue
						}
					}
				}
				attrs[key] = val
			}
		}

		innerText := ""
		// Extract simple inner text only for leaf elements (like <RecordDirectory>...</RecordDirectory>)
		// without advancing past nested child tags.
		if !selfClosing && strings.EqualFold(tagName, "recorddirectory") && i < n {
			nextLT := strings.IndexByte(s[i:], '<')
			if nextLT > 0 {
				innerText = s[i : i+nextLT]
			}
		}

		onTag(pos, tagName, attrs, innerText)
	}
}

func firstAttr(attrs map[string]string, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, ok := attrs[k]; ok {
			return v, true
		}
	}
	return "", false
}

func normalizeDeviceAttr(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "-" {
		return ""
	}
	return s
}

func indexCaseInsensitive(haystack, needleLower string) int {
	if len(needleLower) == 0 || len(haystack) < len(needleLower) {
		return -1
	}
	first := needleLower[0]
	limit := len(haystack) - len(needleLower)
	for i := 0; i <= limit; i++ {
		c := haystack[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == first && strings.EqualFold(haystack[i:i+len(needleLower)], needleLower) {
			return i
		}
	}
	return -1
}

func isXMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func unescapeXMLAttr(v string) string {
	if !strings.ContainsRune(v, '&') {
		return v
	}
	r := strings.NewReplacer(
		"&apos;", "'",
		"&quot;", `"`,
		"&lt;", "<",
		"&gt;", ">",
		"&amp;", "&",
	)
	return r.Replace(v)
}

func parseIndex(raw string, minVal, maxVal int) (int, bool) {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < minVal || v > maxVal {
		return 0, false
	}
	return v, true
}

func parseBoolAttr(v string) bool {
	s := strings.TrimSpace(strings.ToLower(v))
	return s == "1" || s == "true"
}

func boolFloat(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func driverCodeToName(code string) string {
	switch strings.TrimSpace(code) {
	case "1":
		return "MME"
	case "3":
		return "WDM"
	case "4":
		return "KS"
	case "5":
		return "ASIO"
	default:
		return ""
	}
}

func vbanPurpose(lowerTag string) string {
	switch lowerTag {
	case "vbanstreamout":
		return "向外发送音频流"
	case "vbanstreamin":
		return "接收网络音频流"
	case "vbancommandin":
		return "接收网络控制命令"
	case "vbandatain":
		return "接收网络 MIDI/数据"
	case "vbandataout":
		return "发送网络 MIDI/数据"
	case "vbanframeout":
		return "向外发送视频/画面流"
	default:
		return "VBAN 全局网络功能"
	}
}

func sanitizeHost(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= 96 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}
