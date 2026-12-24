package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/st3fan/vnc-honeypot/internal/plant"
)

const (
	Width  = 1024
	Height = 640
)

// SCADA HMI palette.
var (
	colBG          = color.RGBA{0x0d, 0x15, 0x1e, 0xff}
	colHeaderBG    = color.RGBA{0x11, 0x1b, 0x27, 0xff}
	colCardBG      = color.RGBA{0x16, 0x22, 0x30, 0xff}
	colInsetBG     = color.RGBA{0x0f, 0x18, 0x22, 0xff}
	colBorder      = color.RGBA{0x2a, 0x3f, 0x55, 0xff}
	colBorderLight = color.RGBA{0x47, 0x67, 0x86, 0xff}
	colHover       = color.RGBA{0x38, 0xbd, 0xf8, 0xff}

	colGreen    = color.RGBA{0x22, 0xc5, 0x5e, 0xff}
	colGreenDim = color.RGBA{0x14, 0x45, 0x29, 0xff}
	colAmber    = color.RGBA{0xf5, 0x9e, 0x0b, 0xff}
	colAmberDim = color.RGBA{0x4b, 0x32, 0x0e, 0xff}
	colRed      = color.RGBA{0xef, 0x44, 0x44, 0xff}
	colRedDim   = color.RGBA{0x4d, 0x19, 0x19, 0xff}
	colCyan     = color.RGBA{0x38, 0xbd, 0xf8, 0xff}
	colCyanDim  = color.RGBA{0x11, 0x36, 0x4a, 0xff}
	colSlateBtn = color.RGBA{0x24, 0x34, 0x46, 0xff}

	colTextPrimary = color.RGBA{0xe2, 0xe8, 0xf0, 0xff}
	colTextMuted   = color.RGBA{0x94, 0xa3, 0xb8, 0xff}
	colTextDark    = color.RGBA{0x0a, 0x10, 0x17, 0xff}
	colGridLine    = color.RGBA{0x1f, 0x30, 0x42, 0xff}
)

// Control describes an interactive clickable region on the Hydro Control Panel.
type Control struct {
	ID    string
	Label string
	Rect  image.Rectangle
}

var controls = buildControls()

func buildControls() []Control {
	var list []Control

	// Per-unit controls: gate [-], gate [+], and RUN/STOP toggle switch.
	for i := 0; i < plant.NumUnits; i++ {
		x0 := 16 + i*(320+16)
		id := i + 1
		list = append(list,
			Control{
				ID:    fmt.Sprintf("unit%d_gate_down", id),
				Label: fmt.Sprintf("Unit %d Gate -10%%", id),
				Rect:  image.Rect(x0+14, 314, x0+52, 338),
			},
			Control{
				ID:    fmt.Sprintf("unit%d_gate_up", id),
				Label: fmt.Sprintf("Unit %d Gate +10%%", id),
				Rect:  image.Rect(x0+268, 314, x0+306, 338),
			},
			Control{
				ID:    fmt.Sprintf("unit%d_toggle", id),
				Label: fmt.Sprintf("Unit %d Toggle", id),
				Rect:  image.Rect(x0+14, 348, x0+306, 382),
			},
		)
	}

	// Station switchboard (x: 16..592, y: 402..626), 3x2 grid + bottom trip row.
	swSpecs := []struct {
		id    string
		label string
	}{
		{"spillway_gate", "Spillway Gate"},
		{"grid_tie", "230kV Grid Tie"},
		{"cooling_pumps", "Cooling Pumps"},
		{"governor_mode", "Governor Mode"},
		{"avr_mode", "AVR Excitation"},
		{"alarm_ack", "Alarm Ack"},
	}
	for idx, sp := range swSpecs {
		col := idx % 3
		row := idx / 3
		rx := 28 + col*(176+12)
		ry := 436 + row*(58+10)
		list = append(list, Control{
			ID:    sp.id,
			Label: sp.label,
			Rect:  image.Rect(rx, ry, rx+176, ry+58),
		})
	}

	list = append(list,
		Control{
			ID:    "emergency_scram",
			Label: "Emergency Trip",
			Rect:  image.Rect(28, 572, 298, 614),
		},
		Control{
			ID:    "reset_trip",
			Label: "Reset Trip",
			Rect:  image.Rect(310, 572, 580, 614),
		},
	)

	return list
}

// LayoutControls returns a copy of all interactive control hitboxes.
func LayoutControls() []Control {
	out := make([]Control, len(controls))
	copy(out, controls)
	return out
}

// HitTest returns the control containing (x, y), if any.
func HitTest(x, y int) (Control, bool) {
	pt := image.Pt(x, y)
	for _, c := range controls {
		if pt.In(c.Rect) {
			return c, true
		}
	}
	return Control{}, false
}

// Render draws the complete 1024x640 Hydro Control Panel frame.
func Render(snap plant.StateSnapshot, hoverX, hoverY int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, Width, Height))
	fillRect(img, img.Bounds(), colBG)

	hoverID := ""
	if c, ok := HitTest(hoverX, hoverY); ok {
		hoverID = c.ID
	}

	drawHeader(img, snap)
	drawKPIStrip(img, snap)
	for i := 0; i < plant.NumUnits; i++ {
		drawUnitCard(img, i, snap.Units[i], hoverID)
	}
	drawSwitchboard(img, snap, hoverID)
	drawSparkline(img, snap)
	drawEventLog(img, snap)

	return img
}

func drawHeader(img *image.RGBA, snap plant.StateSnapshot) {
	fillRect(img, image.Rect(0, 0, Width, 54), colHeaderBG)
	fillRect(img, image.Rect(0, 52, Width, 54), colCyan)

	// Accent badge on left.
	fillRect(img, image.Rect(16, 12, 22, 42), colCyan)
	DrawText(img, 32, 12, "WHITBY GENERATING STATION", colTextPrimary, 2)
	DrawText(img, 32, 34, "HYDRO CONTROL PANEL  //  SCADA HMI v4.2", colCyan, 1)

	// Station status pill.
	statusBG := colGreenDim
	statusBorder := colGreen
	statusFG := colGreen
	statusText := "NORMAL"
	switch snap.Status {
	case "WARNING":
		statusBG, statusBorder, statusFG, statusText = colAmberDim, colAmber, colAmber, "WARNING"
	case "TRIPPED":
		statusBG, statusBorder, statusFG, statusText = colRedDim, colRed, colRed, "TRIPPED"
	}
	pill := image.Rect(630, 12, 742, 40)
	fillRect(img, pill, statusBG)
	strokeRect(img, pill, statusBorder, 1)
	fillCircle(img, pill.Min.X+14, pill.Min.Y+14, 5, statusFG)
	DrawText(img, pill.Min.X+28, pill.Min.Y+10, statusText, statusFG, 1)

	// UTC clock & active operators.
	clockStr := snap.Timestamp.UTC().Format("2006-01-02 15:04:05 UTC")
	DrawText(img, 760, 14, clockStr, colTextPrimary, 1)
	DrawText(img, 760, 30, fmt.Sprintf("OPERATORS ONLINE: %d", snap.ActiveClients), colTextMuted, 1)
}

func drawKPIStrip(img *image.RGBA, snap plant.StateSnapshot) {
	freqCol := colGreen
	if math.Abs(snap.GridFreqHz-60.0) > 0.15 {
		freqCol = colAmber
	}
	busCol := colGreen
	busSub := "TIE CLOSED"
	if !snap.GridTieClosed {
		busCol = colRed
		busSub = "TIE OPEN"
	}
	spillSub := "SPILL CLOSED"
	if snap.SpillwayOpen {
		spillSub = fmt.Sprintf("SPILL %.0f m3/s", snap.SpillFlowCMS)
	}
	genCol := colCyan
	if !snap.AVRAuto {
		genCol = colAmber
	}

	kpis := []struct {
		label string
		value string
		sub   string
		valC  color.RGBA
		bar   float64
	}{
		{
			label: "TOTAL OUTPUT",
			value: fmt.Sprintf("%.1f MW", snap.TotalOutputMW),
			sub:   fmt.Sprintf("CAP %.0f MW", plant.TotalRatedMW),
			valC:  colCyan,
			bar:   snap.TotalOutputMW / plant.TotalRatedMW,
		},
		{
			label: "GRID FREQ",
			value: fmt.Sprintf("%.2f Hz", snap.GridFreqHz),
			sub:   "NOMINAL 60.00 Hz",
			valC:  freqCol,
			bar:   -1,
		},
		{
			label: "230KV BUS",
			value: fmt.Sprintf("%.1f kV", snap.GridBusKV),
			sub:   busSub,
			valC:  busCol,
			bar:   -1,
		},
		{
			label: "NET HEAD",
			value: fmt.Sprintf("%.1f m", snap.NetHeadM),
			sub:   fmt.Sprintf("HW %.1f/TW %.1f", snap.HeadwaterM, snap.TailwaterM),
			valC:  colTextPrimary,
			bar:   -1,
		},
		{
			label: "TURBINE FLOW",
			value: fmt.Sprintf("%.0f m3/s", snap.TotalFlowCMS),
			sub:   spillSub,
			valC:  colTextPrimary,
			bar:   -1,
		},
		{
			label: "GEN BUS",
			value: fmt.Sprintf("%.1f kV", snap.GenVoltageKV),
			sub:   fmt.Sprintf("PF %.2f LAG", snap.PowerFactor),
			valC:  genCol,
			bar:   -1,
		},
	}

	for i, k := range kpis {
		x0 := 16 + i*(157+10)
		rect := image.Rect(x0, 62, x0+157, 148)
		fillRect(img, rect, colCardBG)
		strokeRect(img, rect, colBorder, 1)
		fillRect(img, image.Rect(x0, 62, x0+157, 65), k.valC)

		DrawText(img, x0+10, 74, k.label, colTextMuted, 1)
		scale := 2
		vw, _ := MeasureText(k.value, scale)
		if vw > 140 {
			scale = 1
		}
		vy := 92
		if scale == 1 {
			vy = 98
		}
		DrawText(img, x0+10, vy, k.value, k.valC, scale)
		if k.bar >= 0 {
			barRect := image.Rect(x0+10, 114, x0+147, 122)
			drawProgressBar(img, barRect, k.bar, colCyan)
		}
		DrawText(img, x0+10, 130, k.sub, colTextMuted, 1)
	}
}

func drawUnitCard(img *image.RGBA, idx int, u plant.UnitSnapshot, hoverID string) {
	x0 := 16 + idx*(320+16)
	card := image.Rect(x0, 158, x0+320, 392)
	fillRect(img, card, colCardBG)

	accent := colTextMuted
	badgeBG := colSlateBtn
	switch u.Status {
	case "ONLINE":
		accent, badgeBG = colGreen, colGreenDim
	case "STARTING":
		accent, badgeBG = colCyan, colCyanDim
	case "WARNING":
		accent, badgeBG = colAmber, colAmberDim
	case "TRIPPED":
		accent, badgeBG = colRed, colRedDim
	}

	strokeRect(img, card, colBorder, 1)
	fillRect(img, image.Rect(x0, 158, x0+320, 162), accent)

	// Header & status badge.
	DrawText(img, x0+14, 174, u.Name, colTextPrimary, 1)
	badge := image.Rect(x0+224, 169, x0+306, 187)
	fillRect(img, badge, badgeBG)
	strokeRect(img, badge, accent, 1)
	drawCenteredText(img, badge, u.Status, accent, 1)

	fillRect(img, image.Rect(x0+14, 193, x0+306, 194), colBorder)

	// Big MW readout.
	mwStr := fmt.Sprintf("%.1f MW", u.OutputMW)
	mwCol := colCyan
	if u.Tripped {
		mwCol = colRed
	} else if !u.Online {
		mwCol = colTextMuted
	}
	DrawText(img, x0+14, 204, mwStr, mwCol, 2)
	DrawText(img, x0+208, 208, fmt.Sprintf("%5.1f RPM", u.RPM), colTextPrimary, 1)

	// Telemetry rows.
	statorCol := tempColor(u.StatorTempC, 105, 125)
	bearingCol := tempColor(u.BearingTempC, 70, 82)
	oilCol := colTextPrimary
	if u.GovOilBar < 100 || u.GovOilBar > 145 {
		oilCol = colAmber
	}

	drawMetricPair(img, x0+14, 234, "FLOW:", fmt.Sprintf("%5.1f m3/s", u.FlowCMS), colTextPrimary)
	drawMetricPair(img, x0+164, 234, "OIL:", fmt.Sprintf("%5.1f bar", u.GovOilBar), oilCol)
	drawMetricPair(img, x0+14, 254, "STATOR:", fmt.Sprintf("%4.1f°C", u.StatorTempC), statorCol)
	drawMetricPair(img, x0+164, 254, "BEARING:", fmt.Sprintf("%4.1f°C", u.BearingTempC), bearingCol)

	if u.Tripped && u.TripReason != "" {
		DrawText(img, x0+14, 274, "FAULT: "+u.TripReason, colRed, 1)
	} else {
		DrawText(img, x0+14, 274, fmt.Sprintf("GATE TARGET: %.0f%%   ACTUAL: %.0f%%", u.GateTarget, u.GateActual), colTextMuted, 1)
	}

	// Wicket gate label + [-] [bar] [+]
	DrawText(img, x0+14, 296, "WICKET GATE POSITION", colTextMuted, 1)

	id := idx + 1
	downID := fmt.Sprintf("unit%d_gate_down", id)
	upID := fmt.Sprintf("unit%d_gate_up", id)
	toggleID := fmt.Sprintf("unit%d_toggle", id)

	downRect := image.Rect(x0+14, 314, x0+52, 338)
	drawButton(img, downRect, "-", colSlateBtn, colBorderLight, colTextPrimary, hoverID == downID)

	barRect := image.Rect(x0+60, 316, x0+260, 336)
	drawProgressBar(img, barRect, u.GateActual/100.0, colCyan)
	drawCenteredText(img, barRect, fmt.Sprintf("%.0f%%", u.GateActual), colTextPrimary, 1)

	upRect := image.Rect(x0+268, 314, x0+306, 338)
	drawButton(img, upRect, "+", colSlateBtn, colBorderLight, colTextPrimary, hoverID == upID)

	// Main unit switch.
	toggleRect := image.Rect(x0+14, 348, x0+306, 382)
	var btnBG, btnBorder, btnFG color.RGBA
	var btnLabel string
	switch {
	case u.Tripped:
		btnBG, btnBorder, btnFG = colRedDim, colRed, colRed
		btnLabel = fmt.Sprintf("UNIT %d: TRIPPED [CLICK RESET]", id)
	case u.Online:
		btnBG, btnBorder, btnFG = colGreenDim, colGreen, colGreen
		btnLabel = fmt.Sprintf("UNIT %d: ONLINE  [CLICK STOP]", id)
	default:
		btnBG, btnBorder, btnFG = colSlateBtn, colBorderLight, colTextPrimary
		btnLabel = fmt.Sprintf("UNIT %d: STOPPED [CLICK START]", id)
	}
	drawButton(img, toggleRect, btnLabel, btnBG, btnBorder, btnFG, hoverID == toggleID)
}

func drawSwitchboard(img *image.RGBA, snap plant.StateSnapshot, hoverID string) {
	panel := image.Rect(16, 402, 592, 626)
	fillRect(img, panel, colCardBG)
	strokeRect(img, panel, colBorder, 1)
	DrawText(img, 28, 414, "STATION SWITCHBOARD & PROTECTION", colTextPrimary, 1)
	fillRect(img, image.Rect(28, 428, 580, 429), colBorder)

	type swView struct {
		id     string
		title  string
		state  string
		bg     color.RGBA
		border color.RGBA
		fg     color.RGBA
	}

	spillView := swView{id: "spillway_gate", title: "SPILLWAY GATE", state: "CLOSED", bg: colInsetBG, border: colBorderLight, fg: colTextPrimary}
	if snap.SpillwayOpen {
		spillView.state, spillView.bg, spillView.border, spillView.fg = "OPEN", colAmberDim, colAmber, colAmber
	}

	tieView := swView{id: "grid_tie", title: "230KV GRID TIE", state: "CLOSED", bg: colGreenDim, border: colGreen, fg: colGreen}
	if !snap.GridTieClosed {
		tieView.state, tieView.bg, tieView.border, tieView.fg = "OPEN", colRedDim, colRed, colRed
	}

	coolView := swView{id: "cooling_pumps", title: "COOLING PUMPS", state: "ON", bg: colGreenDim, border: colGreen, fg: colGreen}
	if !snap.CoolingOn {
		coolView.state, coolView.bg, coolView.border, coolView.fg = "OFF", colRedDim, colRed, colRed
	}

	govView := swView{id: "governor_mode", title: "GOVERNOR MODE", state: "AUTO", bg: colCyanDim, border: colCyan, fg: colCyan}
	if !snap.GovernorAuto {
		govView.state, govView.bg, govView.border, govView.fg = "MANUAL", colAmberDim, colAmber, colAmber
	}

	avrView := swView{id: "avr_mode", title: "AVR EXCITATION", state: "AUTO", bg: colCyanDim, border: colCyan, fg: colCyan}
	if !snap.AVRAuto {
		avrView.state, avrView.bg, avrView.border, avrView.fg = "MANUAL", colAmberDim, colAmber, colAmber
	}

	ackView := swView{id: "alarm_ack", title: "ALARM ACK", state: "NORMAL", bg: colInsetBG, border: colBorderLight, fg: colTextMuted}
	if snap.AlarmActive {
		ackView.state, ackView.bg, ackView.border, ackView.fg = "ACK ALARM", colAmberDim, colAmber, colAmber
	} else if snap.AlarmAcked {
		ackView.state, ackView.bg, ackView.border, ackView.fg = "ACKED", colCyanDim, colCyan, colCyan
	}

	switches := []swView{spillView, tieView, coolView, govView, avrView, ackView}
	for idx, sw := range switches {
		col := idx % 3
		row := idx / 3
		rx := 28 + col*(176+12)
		ry := 436 + row*(58+10)
		rect := image.Rect(rx, ry, rx+176, ry+58)
		fillRect(img, rect, sw.bg)
		bCol := sw.border
		bW := 1
		if hoverID == sw.id {
			bCol = colHover
			bW = 2
		}
		strokeRect(img, rect, bCol, bW)
		fillCircle(img, rx+14, ry+16, 4, sw.fg)
		DrawText(img, rx+26, ry+12, sw.title, colTextMuted, 1)
		DrawText(img, rx+14, ry+34, "[ "+sw.state+" ]", sw.fg, 1)
	}

	// Emergency Trip & Reset Trip buttons.
	scramRect := image.Rect(28, 572, 298, 614)
	scramBG := colRed
	scramFG := colTextPrimary
	scramLabel := "EMERGENCY TRIP"
	if snap.ScramActive {
		scramBG = colRedDim
		scramFG = colRed
		scramLabel = "SCRAM ACTIVE"
	}
	drawButton(img, scramRect, scramLabel, scramBG, colRed, scramFG, hoverID == "emergency_scram")

	resetRect := image.Rect(310, 572, 580, 614)
	resetBG := colSlateBtn
	resetBorder := colBorderLight
	resetFG := colTextPrimary
	if snap.ScramActive || snap.Status == "TRIPPED" {
		resetBG = colAmberDim
		resetBorder = colAmber
		resetFG = colAmber
	}
	drawButton(img, resetRect, "RESET TRIP", resetBG, resetBorder, resetFG, hoverID == "reset_trip")
}

func drawSparkline(img *image.RGBA, snap plant.StateSnapshot) {
	box := image.Rect(604, 402, 1008, 506)
	fillRect(img, box, colCardBG)
	strokeRect(img, box, colBorder, 1)

	DrawText(img, 616, 412, "STATION OUTPUT TREND (MW)", colTextPrimary, 1)
	DrawText(img, 924, 412, fmt.Sprintf("%.1f MW", snap.TotalOutputMW), colCyan, 1)

	plot := image.Rect(644, 428, 996, 494)
	fillRect(img, plot, colInsetBG)
	strokeRect(img, plot, colBorder, 1)

	// Horizontal reference lines for 0, 70, 140 MW.
	for _, mw := range []float64{0, 70, 140} {
		yy := plot.Max.Y - 1 - int((mw/140.0)*float64(plot.Dy()-2))
		fillRect(img, image.Rect(plot.Min.X, yy, plot.Max.X, yy+1), colGridLine)
		DrawText(img, 612, yy-4, fmt.Sprintf("%3.0f", mw), colTextMuted, 1)
	}

	hist := snap.MWHistory
	if len(hist) < 2 {
		return
	}
	maxMW := 140.0
	for i := 0; i < len(hist); i++ {
		px := plot.Min.X + int(float64(i)/float64(len(hist)-1)*float64(plot.Dx()-1))
		val := hist[i]
		if val < 0 {
			val = 0
		}
		if val > maxMW {
			val = maxMW
		}
		py := plot.Max.Y - 2 - int((val/maxMW)*float64(plot.Dy()-4))
		// Subtle filled area under curve.
		for yy := py + 1; yy < plot.Max.Y-1; yy++ {
			off := img.PixOffset(px, yy)
			img.Pix[off] = colCyanDim.R
			img.Pix[off+1] = colCyanDim.G
			img.Pix[off+2] = colCyanDim.B
			img.Pix[off+3] = 0xff
		}
		if i > 0 {
			prevX := plot.Min.X + int(float64(i-1)/float64(len(hist)-1)*float64(plot.Dx()-1))
			prevVal := hist[i-1]
			if prevVal < 0 {
				prevVal = 0
			}
			if prevVal > maxMW {
				prevVal = maxMW
			}
			prevY := plot.Max.Y - 2 - int((prevVal/maxMW)*float64(plot.Dy()-4))
			drawLine(img, prevX, prevY, px, py, colCyan)
			drawLine(img, prevX, prevY+1, px, py+1, colCyan)
		}
	}
}

func drawEventLog(img *image.RGBA, snap plant.StateSnapshot) {
	box := image.Rect(604, 514, 1008, 626)
	fillRect(img, box, colCardBG)
	strokeRect(img, box, colBorder, 1)

	DrawText(img, 616, 524, "OPERATOR & ALARM LOG", colTextPrimary, 1)
	fillRect(img, image.Rect(616, 538, 996, 539), colBorder)

	events := snap.Events
	start := 0
	if len(events) > 5 {
		start = len(events) - 5
	}
	y := 546
	for i := start; i < len(events); i++ {
		ev := events[i]
		sevCol := colCyan
		switch ev.Severity {
		case "WARN":
			sevCol = colAmber
		case "ALARM":
			sevCol = colRed
		}
		ts := ev.Time.UTC().Format("15:04:05")
		msg := ev.Message
		if len(msg) > 30 {
			msg = msg[:30]
		}
		DrawText(img, 616, y, ts, colTextMuted, 1)
		DrawText(img, 688, y, fmt.Sprintf("[%-5s]", ev.Severity), sevCol, 1)
		DrawText(img, 750, y, msg, colTextPrimary, 1)
		y += 15
	}
}

func drawMetricPair(img *image.RGBA, x, y int, label, value string, valCol color.RGBA) {
	DrawText(img, x, y, label, colTextMuted, 1)
	lw, _ := MeasureText(label, 1)
	DrawText(img, x+lw+4, y, value, valCol, 1)
}

func drawButton(img *image.RGBA, r image.Rectangle, label string, bg, border, fg color.RGBA, hovered bool) {
	fillRect(img, r, bg)
	bCol := border
	bW := 1
	if hovered {
		bCol = colHover
		bW = 2
	}
	strokeRect(img, r, bCol, bW)
	drawCenteredText(img, r, label, fg, 1)
}

func drawProgressBar(img *image.RGBA, r image.Rectangle, frac float64, fillCol color.RGBA) {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	fillRect(img, r, colInsetBG)
	innerW := r.Dx() - 2
	fillW := int(math.Round(frac * float64(innerW)))
	if fillW > 0 {
		fillRect(img, image.Rect(r.Min.X+1, r.Min.Y+1, r.Min.X+1+fillW, r.Max.Y-1), fillCol)
	}
	strokeRect(img, r, colBorderLight, 1)
}

func drawCenteredText(img *image.RGBA, r image.Rectangle, s string, col color.RGBA, scale int) {
	tw, th := MeasureText(s, scale)
	tx := r.Min.X + (r.Dx()-tw)/2
	ty := r.Min.Y + (r.Dy()-th)/2
	DrawText(img, tx, ty, s, col, scale)
}

func tempColor(temp, warn, trip float64) color.RGBA {
	switch {
	case temp >= trip:
		return colRed
	case temp >= warn:
		return colAmber
	default:
		return colGreen
	}
}

func fillRect(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	r = r.Intersect(img.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := img.PixOffset(r.Min.X, y)
		for x := r.Min.X; x < r.Max.X; x++ {
			img.Pix[off] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = c.A
			off += 4
		}
	}
}

func strokeRect(img *image.RGBA, r image.Rectangle, c color.RGBA, width int) {
	if width < 1 {
		width = 1
	}
	fillRect(img, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+width), c)
	fillRect(img, image.Rect(r.Min.X, r.Max.Y-width, r.Max.X, r.Max.Y), c)
	fillRect(img, image.Rect(r.Min.X, r.Min.Y, r.Min.X+width, r.Max.Y), c)
	fillRect(img, image.Rect(r.Max.X-width, r.Min.Y, r.Max.X, r.Max.Y), c)
}

func fillCircle(img *image.RGBA, cx, cy, rad int, c color.RGBA) {
	b := img.Bounds()
	r2 := rad * rad
	for dy := -rad; dy <= rad; dy++ {
		yy := cy + dy
		if yy < b.Min.Y || yy >= b.Max.Y {
			continue
		}
		for dx := -rad; dx <= rad; dx++ {
			if dx*dx+dy*dy > r2 {
				continue
			}
			xx := cx + dx
			if xx < b.Min.X || xx >= b.Max.X {
				continue
			}
			off := img.PixOffset(xx, yy)
			img.Pix[off] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = c.A
		}
	}
}

func drawLine(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	b := img.Bounds()
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	sx := -1
	if x0 < x1 {
		sx = 1
	}
	sy := -1
	if y0 < y1 {
		sy = 1
	}
	err := dx - dy
	for {
		if x0 >= b.Min.X && x0 < b.Max.X && y0 >= b.Min.Y && y0 < b.Max.Y {
			off := img.PixOffset(x0, y0)
			img.Pix[off] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = c.A
		}
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}
