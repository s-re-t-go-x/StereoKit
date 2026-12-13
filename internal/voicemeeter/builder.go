package voicemeeter

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"stereo-kit/internal/filesafety"
)

// MAXPNAMELEN for Windows MME waveIn/waveOut device names is 32 UTF-16 units including NUL (31 chars).
const maxMMENameLen = 31

// PhysicalOutputSelection describes the chosen Output A1 device (fixed MME).
type PhysicalOutputSelection struct {
	EndpointID   string
	FriendlyName string
	MMEName      string
	Source       string // "pre_captured" | "fallback_first" | "user_selected"
}

// StripConfig configures a single VoiceMeeter Banana Strip (1..5).
type StripConfig struct {
	Index      int     // 1..5
	DeviceName string  // Strip 1 empty; Strip 2/3 MME <= 31 chars
	DriverType string  // "MME" (Strip 2/3)
	PanX       float64 // Strip 2/4: -0.5; Strip 3/5: +0.5
	PanY       float64
	GainDB     float64
	Mute       bool // Strip 1 = true
	A1         bool
	A2         bool
	A3         bool
	B1         bool
	B2         bool
}

// StereoConfigSpec is the immutable specification built into a Banana XML configuration.
type StereoConfigSpec struct {
	OutputA1        PhysicalOutputSelection
	Strips          [5]StripConfig
	RecordDirectory string
	GeneratedAt     time.Time
}

// TruncateMMEName truncates a Windows audio friendly name to at most 31 UTF-16 code units.
func TruncateMMEName(friendly string) string {
	u := utf16.Encode([]rune(friendly))
	if len(u) <= maxMMENameLen {
		return friendly
	}
	u = u[:maxMMENameLen]
	// Avoid leaving a dangling high surrogate at index 30.
	if u[len(u)-1] >= 0xD800 && u[len(u)-1] <= 0xDBFF {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u))
}

// DefaultStereoConfigSpec constructs the standard Banana left/right stereo split configuration.
func DefaultStereoConfigSpec(a1 PhysicalOutputSelection, vmDocsDir string, now time.Time) StereoConfigSpec {
	if a1.MMEName == "" && a1.FriendlyName != "" {
		a1.MMEName = TruncateMMEName(a1.FriendlyName)
	} else {
		a1.MMEName = TruncateMMEName(a1.MMEName)
	}
	if now.IsZero() {
		now = time.Now()
	}

	return StereoConfigSpec{
		OutputA1:        a1,
		RecordDirectory: vmDocsDir,
		GeneratedAt:     now,
		Strips: [5]StripConfig{
			{
				Index: 1,
				Mute:  true,
			},
			{
				Index:      2,
				DeviceName: TruncateMMEName("CABLE Output (VB-Audio Virtual Cable)"),
				DriverType: "MME",
				PanX:       -0.5,
				PanY:       0.0,
				A1:         true,
			},
			{
				Index:      3,
				DeviceName: TruncateMMEName("Line 1 (Virtual Audio Cable)"),
				DriverType: "MME",
				PanX:       0.5,
				PanY:       0.0,
				A1:         true,
			},
			{
				Index: 4,
				PanX:  -0.5,
				PanY:  0.5,
				A1:    true,
				B1:    true,
			},
			{
				Index: 5,
				PanX:  0.5,
				PanY:  0.5,
				A1:    true,
				B2:    true,
			},
		},
	}
}

// BuildBananaXML validates spec and serializes it into a genuine VoiceMeeter Banana XML document
// calibrated against real Menu -> Save Settings output (busa/busa2/busa3/busb/busb2, dblevel,
// Panel3Dx/Panel3Dy, MME type='1' 31-char names, and <VoiceMeeterRecorder><RecordDirectory>).
func BuildBananaXML(spec StereoConfigSpec) ([]byte, error) {
	if spec.OutputA1.MMEName == "" {
		return nil, errors.New("未选择监听输出设备 Output A1")
	}
	a1MME := TruncateMMEName(spec.OutputA1.MMEName)

	var buf bytes.Buffer
	buf.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\r\n")
	buf.WriteString("<VBAudioVoicemeeterSettings>\r\n")
	buf.WriteString("<VoiceMeeterDeviceConfiguration>\r\n")
	buf.WriteString("\t<OptionDev mme='1024' wdm='512' ks='512' asio='0' srasio='0' msA1='0.00' msA2='0.00' msA3='0.00' />\r\n")
	for i := 0; i < 3; i++ {
		st := spec.Strips[i]
		if st.DeviceName == "" {
			fmt.Fprintf(&buf, "\t<InputDev index='%d' name=\"-\" />\r\n", i+1)
		} else {
			devName := TruncateMMEName(st.DeviceName)
			fmt.Fprintf(&buf, "\t<InputDev index='%d' type='1' name=\"%s\" />\r\n", i+1, escapeXMLAttr(devName))
		}
	}
	fmt.Fprintf(&buf, "\t<OutputDev index='1' type='1' name=\"%s\" />\r\n", escapeXMLAttr(a1MME))
	buf.WriteString("\t<OutputDev index='2' name=\"-\" pOut1='0' pOut2='0' pOut3='0' pOut4='0' pOut5='0' pOut6='0' pOut7='0' pOut8='0' />\r\n")
	buf.WriteString("\t<OutputDev index='3' name=\"-\" pOut1='0' pOut2='0' pOut3='0' pOut4='0' pOut5='0' pOut6='0' pOut7='0' pOut8='0' />\r\n")
	buf.WriteString("\t<MIDIDevIn index='1' name=\"-\" />\r\n")
	buf.WriteString("\t<MIDIDevIn index='2' name=\"-\" />\r\n")
	buf.WriteString("\t<MIDIDevOut index='1' name=\"-\" />\r\n")
	buf.WriteString("</VoiceMeeterDeviceConfiguration>\r\n")

	buf.WriteString("<VoiceMeeterParameters>\r\n")
	buf.WriteString("\t<LabelStrip1></LabelStrip1>\r\n")
	buf.WriteString("\t<LabelStrip2></LabelStrip2>\r\n")
	buf.WriteString("\t<LabelStrip3></LabelStrip3>\r\n")
	buf.WriteString("\t<LabelVirtualStrip1></LabelVirtualStrip1>\r\n")
	buf.WriteString("\t<LabelVirtualStrip2></LabelVirtualStrip2>\r\n")
	buf.WriteString("\t<VMOptions MonitorOnSEL='0' SliderRelative='0' />\r\n")
	buf.WriteString("\t<K7BUSRoute busa='1' busa2='1' busa3='1' busb='1' busb2='1' dblevel='0.00' />\r\n")

	for i, st := range spec.Strips {
		idx := i + 1
		fmt.Fprintf(
			&buf,
			"\t<Strip index='%d' mute='%d' vaio='0' solo='0' mono='0' muc='0' prg_c='0' prg_g='0' busa='%d' busa2='%d' busa3='%d' busb='%d' busb2='%d' karaoke='0' dblevel='%.2f' dblimit='12.00' />\r\n",
			idx, b2i(st.Mute), b2i(st.A1), b2i(st.A2), b2i(st.A3), b2i(st.B1), b2i(st.B2), st.GainDB,
		)
		fmt.Fprintf(
			&buf,
			"\t<StripComp index='%d' gainin='0.00' attack='10.0' release='50.0' knee='0.50' comprate='1.000' threshold='-40.00' automakeup='1' gainout='0.00' />\r\n",
			idx,
		)
		gateAttack := "20.0"
		if idx <= 3 {
			gateAttack = "10.0"
		}
		fmt.Fprintf(
			&buf,
			"\t<StripGate index='%d' thresin='-60.00' damping='-60.00' bpsidechain='100' attack='%s' hold='200.0' release='1250.0' />\r\n",
			idx, gateAttack,
		)
		if idx <= 3 {
			panelType := 0
			if idx == 1 {
				panelType = 1
			}
			fmt.Fprintf(
				&buf,
				"\t<Strip index='%d' paneltype='%d' Panel3Dx='%.3f' Panel3Dy='%.3f' ColorPanelx='0.000' ColorPanely='0.000' ModPanelx='0.000' ModPanely='0.000' audibility_c='0.00' audibility_g='0.00' />\r\n",
				idx, panelType, st.PanX, st.PanY,
			)
		} else {
			fmt.Fprintf(
				&buf,
				"\t<Strip index='%d' EQGain1='0.00' EQGain2='0.00' EQGain3='0.00' Panel3Dx='%.3f' Panel3Dy='%.3f' />\r\n",
				idx, st.PanX, st.PanY,
			)
		}
	}

	for bus := 1; bus <= 5; bus++ {
		mon := 0
		if bus == 1 {
			mon = 1
		}
		fmt.Fprintf(&buf, "\t<Bus index='%d' mute='0' vaio='0' mono='0' cross='0' BusMode='0' EQon='0' SEL='0' monitor='%d' dblevel='0.00' />\r\n", bus, mon)
	}
	buf.WriteString("\t<LabelBus1></LabelBus1>\r\n")
	buf.WriteString("\t<LabelBus2></LabelBus2>\r\n")
	buf.WriteString("\t<LabelBus3></LabelBus3>\r\n")
	buf.WriteString("\t<LabelVirtualBus1></LabelVirtualBus1>\r\n")
	buf.WriteString("\t<LabelVirtualBus2></LabelVirtualBus2>\r\n")
	buf.WriteString("\t<PatchComposite c1='0' c2='0' c3='1' c4='3' c5='5' c6='7' c7='15' c8='16' mode='0' />\r\n")
	buf.WriteString("\t<PatchInsert c1='0' c2='0' c3='0' c4='0' c5='0' c6='0' c7='0' c8='0' c9='0' c10='0' c11='0' c12='0' c13='0' c14='0' c15='0' c16='0' c17='0' c18='0' c19='0' c20='0' c21='0' c22='0' mode='0' />\r\n")
	buf.WriteString("</VoiceMeeterParameters>\r\n")

	buf.WriteString("<VoiceMeeterRecorder>\r\n")
	buf.WriteString("\t<RecordMode RecBus='0' DontPlay='0' Loop='0' MultiTrack='0' TimerStop='0' />\r\n")
	buf.WriteString("\t<RecordArm ArmIn1='1' ArmIn2='1' ArmIn3='1' ArmIn4='1' ArmIn5='1' ArmBus1='1' ArmBus2='0' ArmBus3='0' ArmBus4='0' ArmBus5='0' />\r\n")
	buf.WriteString("\t<RecordLastFileName></RecordLastFileName>\r\n")
	fmt.Fprintf(&buf, "\t<RecordDirectory>%s</RecordDirectory>\r\n", escapeXMLAttr(spec.RecordDirectory))
	buf.WriteString("\t<RecordPrefix></RecordPrefix>\r\n")
	buf.WriteString("\t<RecordParam FileType='3' BitRes='16' TargetSR='0' nbChannel='2' kbps='192' preRecTime='0' />\r\n")
	buf.WriteString("</VoiceMeeterRecorder>\r\n")

	buf.WriteString("<VBANConfiguration>\r\n")
	buf.WriteString("\t<VBAN status=\"0\" username=\"\" color=\"00AA9678\" />\r\n")
	buf.WriteString("</VBANConfiguration>\r\n")
	buf.WriteString("</VBAudioVoicemeeterSettings>\r\n")
	return buf.Bytes(), nil
}

// WriteStereoXML builds the Banana XML and writes it atomically without overwriting existing timestamps.
func WriteStereoXML(vmDocsDir string, spec StereoConfigSpec) (string, []byte, error) {
	if vmDocsDir == "" {
		return "", nil, errors.New("Documents\\Voicemeeter 目录为空")
	}
	data, err := BuildBananaXML(spec)
	if err != nil {
		return "", nil, err
	}
	ts := spec.GeneratedAt
	if ts.IsZero() {
		ts = time.Now()
	}
	stem := "立体音_" + ts.Format("20060102150405")
	writtenPath, err := filesafety.WriteUniqueFileAtomic(vmDocsDir, stem, ".xml", data)
	if err != nil {
		return "", nil, err
	}
	return writtenPath, data, nil
}

// ExpectedRemoteParams returns the strip/bus float parameters for Remote64 Command.Load readback verification.
func ExpectedRemoteParams(spec StereoConfigSpec) map[string]float32 {
	params := make(map[string]float32, len(spec.Strips)*9+1)
	for i, st := range spec.Strips {
		params[fmt.Sprintf("Strip[%d].Mute", i)] = boolFloat(st.Mute)
		params[fmt.Sprintf("Strip[%d].Gain", i)] = float32(st.GainDB)
		params[fmt.Sprintf("Strip[%d].Pan_x", i)] = float32(st.PanX)
		params[fmt.Sprintf("Strip[%d].Pan_y", i)] = float32(st.PanY)
		params[fmt.Sprintf("Strip[%d].A1", i)] = boolFloat(st.A1)
		params[fmt.Sprintf("Strip[%d].A2", i)] = boolFloat(st.A2)
		params[fmt.Sprintf("Strip[%d].A3", i)] = boolFloat(st.A3)
		params[fmt.Sprintf("Strip[%d].B1", i)] = boolFloat(st.B1)
		params[fmt.Sprintf("Strip[%d].B2", i)] = boolFloat(st.B2)
	}
	params["Bus[0].Gain"] = 0
	return params
}

func escapeXMLAttr(v string) string {
	var clean strings.Builder
	clean.Grow(len(v))
	for _, r := range v {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			continue
		}
		clean.WriteRune(r)
	}
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		"'", "&apos;",
		`"`, "&quot;",
	)
	return r.Replace(clean.String())
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
