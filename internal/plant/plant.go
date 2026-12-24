package plant

import (
	"fmt"
	"math"
	"math/rand"
	"sync"
	"time"
)

const (
	NumUnits       = 3
	UnitRatedMW    = 45.0
	TotalRatedMW   = NumUnits * UnitRatedMW
	SyncRPM        = 180.0 // 40-pole synchronous generator on 60 Hz grid
	MaxUnitFlowCMS = 109.0 // m3/s per unit at 100% gate (~45 MW at 46.2 m net head, 91% eff.)
	SpillwayFlow   = 220.0 // m3/s when spillway gate is open
	Gravity        = 9.81
	TurbineEff     = 0.91
	AuxLoadMW      = 1.2
	HistoryCap     = 60
	EventCap       = 20
)

// UnitSnapshot is an immutable snapshot of a turbine-generator unit.
type UnitSnapshot struct {
	ID           int
	Name         string
	Online       bool
	Tripped      bool
	Status       string // ONLINE, STARTING, STOPPED, WARNING, TRIPPED
	GateTarget   float64
	GateActual   float64
	RPM          float64
	FlowCMS      float64
	OutputMW     float64
	StatorTempC  float64
	BearingTempC float64
	GovOilBar    float64
	TripReason   string
}

// StationEvent represents a timestamped message in the HMI event log.
type StationEvent struct {
	Time     time.Time
	Severity string // INFO, WARN, ALARM
	Message  string
}

// StateSnapshot is an immutable snapshot of the entire station state.
type StateSnapshot struct {
	Timestamp     time.Time
	StationName   string
	Status        string // NORMAL, WARNING, TRIPPED
	HeadwaterM    float64
	TailwaterM    float64
	NetHeadM      float64
	TotalOutputMW float64
	TotalFlowCMS  float64
	SpillFlowCMS  float64
	GridFreqHz    float64
	GenVoltageKV  float64
	GridBusKV     float64
	PowerFactor   float64
	SpillwayOpen  bool
	GridTieClosed bool
	CoolingOn     bool
	GovernorAuto  bool
	AVRAuto       bool
	ScramActive   bool
	AlarmActive   bool
	AlarmAcked    bool
	ActiveClients int
	Units         [NumUnits]UnitSnapshot
	MWHistory     []float64
	Events        []StationEvent
}

type unitState struct {
	id           int
	name         string
	online       bool
	tripped      bool
	gateTarget   float64
	gateActual   float64
	rpm          float64
	flowCMS      float64
	outputMW     float64
	statorTempC  float64
	bearingTempC float64
	govOilBar    float64
	tripReason   string
}

// Plant simulates the Whitby Generating Station hydroelectric power plant.
type Plant struct {
	mu            sync.RWMutex
	rng           *rand.Rand
	nowFn         func() time.Time
	stationName   string
	headwaterM    float64
	tailwaterM    float64
	gridFreqHz    float64
	genVoltageKV  float64
	gridBusKV     float64
	powerFactor   float64
	spillwayOpen  bool
	gridTieClosed bool
	coolingOn     bool
	governorAuto  bool
	avrAuto       bool
	scramActive   bool
	alarmActive   bool
	alarmAcked    bool
	activeClients int
	units         [NumUnits]unitState
	mwHistory     []float64
	events        []StationEvent
}

// New creates a new Plant initialized in realistic steady-state operation.
func New() *Plant {
	now := time.Now().UTC()
	p := &Plant{
		rng:           rand.New(rand.NewSource(now.UnixNano())),
		nowFn:         func() time.Time { return time.Now().UTC() },
		stationName:   "WHITBY GENERATING STATION",
		headwaterM:    148.4,
		tailwaterM:    102.2,
		gridFreqHz:    60.00,
		genVoltageKV:  13.80,
		gridBusKV:     230.2,
		powerFactor:   0.95,
		spillwayOpen:  false,
		gridTieClosed: true,
		coolingOn:     true,
		governorAuto:  true,
		avrAuto:       true,
	}

	netHead := p.headwaterM - p.tailwaterM
	initGates := [NumUnits]float64{82, 78, 65}
	initStator := [NumUnits]float64{78.4, 76.1, 71.8}
	initBearing := [NumUnits]float64{52.6, 51.3, 49.4}
	initOil := [NumUnits]float64{128.4, 127.1, 126.5}

	var totalMW float64
	for i := 0; i < NumUnits; i++ {
		flow := MaxUnitFlowCMS * (initGates[i] / 100.0)
		mw := clamp(TurbineEff*Gravity*flow*netHead/1000.0, 0, UnitRatedMW)
		p.units[i] = unitState{
			id:           i + 1,
			name:         fmt.Sprintf("UNIT %d - FRANCIS 45MW", i+1),
			online:       true,
			gateTarget:   initGates[i],
			gateActual:   initGates[i],
			rpm:          SyncRPM,
			flowCMS:      flow,
			outputMW:     mw,
			statorTempC:  initStator[i],
			bearingTempC: initBearing[i],
			govOilBar:    initOil[i],
		}
		totalMW += mw
	}

	// Pre-seed MW history so the sparkline looks live immediately on connect.
	p.mwHistory = make([]float64, HistoryCap)
	for i := 0; i < HistoryCap; i++ {
		wave := math.Sin(float64(i)*0.22)*1.6 + math.Cos(float64(i)*0.09)*0.8
		jitter := (p.rng.Float64() - 0.5) * 0.7
		p.mwHistory[i] = clamp(totalMW+wave+jitter, 0, TotalRatedMW)
	}
	p.mwHistory[HistoryCap-1] = totalMW

	// Pre-seed startup HMI events.
	p.events = []StationEvent{
		{Time: now.Add(-18 * time.Minute), Severity: "INFO", Message: "SCADA HMI ONLINE"},
		{Time: now.Add(-14 * time.Minute), Severity: "INFO", Message: "230KV GRID SYNC OK"},
		{Time: now.Add(-5 * time.Minute), Severity: "INFO", Message: "ALL UNITS NOMINAL"},
	}

	return p
}

// SetActiveClients updates the count of connected VNC clients shown in the header.
func (p *Plant) SetActiveClients(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n < 0 {
		n = 0
	}
	p.activeClients = n
}

// Tick advances the plant simulation by one step (~1s).
func (p *Plant) Tick() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tickLocked()
}

func (p *Plant) tickLocked() {
	now := p.nowFn()
	netHead := clamp(p.headwaterM-p.tailwaterM, 25.0, 60.0)

	// Headwater and tailwater respond gently to spillway discharge.
	if p.spillwayOpen {
		p.headwaterM = clamp(p.headwaterM-0.025, 143.0, 152.0)
		p.tailwaterM = clamp(p.tailwaterM+0.018, 101.0, 106.0)
	} else {
		p.headwaterM += (148.4-p.headwaterM)*0.02 + (p.rng.Float64()-0.5)*0.008
		p.tailwaterM += (102.2-p.tailwaterM)*0.02 + (p.rng.Float64()-0.5)*0.008
	}
	netHead = clamp(p.headwaterM-p.tailwaterM, 25.0, 60.0)

	var totalMW float64
	var runningUnits int
	anyWarn := false
	anyTrip := p.scramActive

	for i := range p.units {
		u := &p.units[i]

		// Determine target gate & RPM.
		desiredGate := 0.0
		desiredRPM := 0.0
		if u.online && !u.tripped {
			desiredGate = u.gateTarget
			desiredRPM = SyncRPM
		}

		// Move wicket gate smoothly.
		gateDelta := desiredGate - u.gateActual
		maxGateStep := 6.0
		if u.tripped {
			maxGateStep = 14.0
		}
		if math.Abs(gateDelta) <= maxGateStep {
			u.gateActual = desiredGate
		} else {
			u.gateActual += math.Copysign(maxGateStep, gateDelta)
		}
		u.gateActual = clamp(u.gateActual, 0, 100)

		// Move RPM smoothly.
		rpmDelta := desiredRPM - u.rpm
		maxRPMStep := 18.0
		if u.tripped {
			maxRPMStep = 26.0
		}
		if math.Abs(rpmDelta) <= maxRPMStep {
			u.rpm = desiredRPM
		} else {
			u.rpm += math.Copysign(maxRPMStep, rpmDelta)
		}
		if u.online && !u.tripped && math.Abs(u.rpm-SyncRPM) < 1.0 {
			freqJitter := 0.0
			if !p.gridTieClosed {
				freqJitter = (p.rng.Float64() - 0.5) * 0.9
			} else {
				freqJitter = (p.rng.Float64() - 0.5) * 0.15
			}
			u.rpm = SyncRPM + freqJitter
		}
		u.rpm = clamp(u.rpm, 0, 210)

		// Flow and power output.
		u.flowCMS = MaxUnitFlowCMS * (u.gateActual / 100.0)
		if u.online && !u.tripped && u.flowCMS > 0.1 {
			u.flowCMS = math.Max(0, u.flowCMS+(p.rng.Float64()-0.5)*0.6)
		}

		rawMW := clamp(TurbineEff*Gravity*u.flowCMS*netHead/1000.0, 0, UnitRatedMW)
		if u.online && !u.tripped {
			runningUnits++
			if p.gridTieClosed {
				speedFactor := clamp(u.rpm/SyncRPM, 0, 1)
				u.outputMW = rawMW * speedFactor
			} else {
				u.outputMW = math.Min(rawMW, AuxLoadMW)
			}
		} else {
			u.outputMW = 0
		}
		totalMW += u.outputMW

		// Governor oil pressure (100-150 bar nominal; dips briefly while moving gate).
		oilTarget := 128.0 + float64(u.id-2)*0.7
		if math.Abs(gateDelta) > 0.5 {
			oilTarget -= 6.5
		}
		if !u.online && !u.tripped {
			oilTarget = 121.0
		}
		u.govOilBar += (oilTarget-u.govOilBar)*0.35 + (p.rng.Float64()-0.5)*0.4
		u.govOilBar = clamp(u.govOilBar, 88.0, 150.0)

		// Bearing and stator temperatures.
		loadRatio := clamp(u.outputMW/UnitRatedMW, 0, 1.1)
		rpmRatio := clamp(u.rpm/SyncRPM, 0, 1.1)

		if p.coolingOn {
			statorTarget := 32.0 + 58.0*loadRatio
			bearingTarget := 26.0 + 34.0*rpmRatio
			if !u.online || u.tripped {
				statorTarget = 28.0
				bearingTarget = 24.0
			}
			u.statorTempC += (statorTarget-u.statorTempC)*0.08 + (p.rng.Float64()-0.5)*0.25
			u.bearingTempC += (bearingTarget-u.bearingTempC)*0.08 + (p.rng.Float64()-0.5)*0.2
		} else {
			// Without cooling pumps, running units heat up noticeably.
			if u.online && !u.tripped {
				u.statorTempC += 1.65 + 1.25*loadRatio + (p.rng.Float64()-0.5)*0.2
				u.bearingTempC += 1.20 + 0.90*rpmRatio + (p.rng.Float64()-0.5)*0.15
			} else {
				u.statorTempC += (28.0 - u.statorTempC) * 0.02
				u.bearingTempC += (24.0 - u.bearingTempC) * 0.02
			}
		}
		u.statorTempC = clamp(u.statorTempC, 20.0, 145.0)
		u.bearingTempC = clamp(u.bearingTempC, 20.0, 98.0)

		// High-temperature protection trips.
		if !u.tripped && (u.statorTempC >= 125.0 || u.bearingTempC >= 82.0) {
			u.tripped = true
			u.online = false
			u.gateTarget = 0
			if u.statorTempC >= 125.0 {
				u.tripReason = "STATOR OVERTEMP"
			} else {
				u.tripReason = "BEARING OVERTEMP"
			}
			p.alarmActive = true
			p.alarmAcked = false
			p.addEventLocked(now, "ALARM", fmt.Sprintf("U%d TRIP: %s", u.id, u.tripReason))
		}

		if u.tripped {
			anyTrip = true
		} else if u.statorTempC >= 105.0 || u.bearingTempC >= 70.0 {
			anyWarn = true
		}
	}

	// Grid frequency & bus voltage.
	if p.gridTieClosed && runningUnits > 0 {
		p.gridFreqHz = 60.00 + (p.rng.Float64()-0.5)*0.04
		p.gridBusKV = 230.2 + (p.rng.Float64()-0.5)*0.6
	} else if !p.gridTieClosed && runningUnits > 0 {
		// Islanded drift.
		targetFreq := 60.15 + math.Sin(float64(now.Unix())*0.3)*0.18
		p.gridFreqHz += (targetFreq-p.gridFreqHz)*0.25 + (p.rng.Float64()-0.5)*0.05
		p.gridBusKV = 0.0
	} else {
		p.gridFreqHz = 60.00 + (p.rng.Float64()-0.5)*0.02
		if p.gridTieClosed {
			p.gridBusKV = 230.0 + (p.rng.Float64()-0.5)*0.4
		} else {
			p.gridBusKV = 0.0
		}
	}

	if p.avrAuto {
		p.genVoltageKV += (13.80-p.genVoltageKV)*0.25 + (p.rng.Float64()-0.5)*0.03
		p.powerFactor += (0.95-p.powerFactor)*0.2 + (p.rng.Float64()-0.5)*0.006
	} else {
		p.genVoltageKV += (p.rng.Float64() - 0.5) * 0.14
		p.powerFactor += (p.rng.Float64() - 0.5) * 0.02
	}
	p.genVoltageKV = clamp(p.genVoltageKV, 12.6, 15.0)
	p.powerFactor = clamp(p.powerFactor, 0.82, 0.99)

	if anyTrip || anyWarn || !p.coolingOn || !p.gridTieClosed {
		if !p.alarmAcked && (anyTrip || anyWarn || !p.coolingOn) {
			p.alarmActive = true
		}
	}

	// Update MW sparkline history.
	p.mwHistory = append(p.mwHistory, totalMW)
	if len(p.mwHistory) > HistoryCap {
		p.mwHistory = p.mwHistory[len(p.mwHistory)-HistoryCap:]
	}
}

// ApplyControl executes a named operator control and returns its label and state change.
func (p *Plant) ApplyControl(controlID string) (label, oldState, newState string, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.nowFn()

	switch controlID {
	case "unit1_toggle", "unit2_toggle", "unit3_toggle":
		idx := int(controlID[4] - '1')
		u := &p.units[idx]
		label = fmt.Sprintf("Unit %d Switch", u.id)
		if u.tripped {
			oldState = "TRIPPED"
			if p.scramActive {
				newState = "TRIPPED (SCRAM LATCHED)"
				p.addEventLocked(now, "WARN", fmt.Sprintf("U%d START BLOCKED: SCRAM", u.id))
				return label, oldState, newState, true
			}
			u.tripped = false
			u.tripReason = ""
			u.online = true
			if u.gateTarget < 40 {
				u.gateTarget = 65
			}
			newState = "ONLINE"
			p.addEventLocked(now, "INFO", fmt.Sprintf("U%d RESET & STARTING", u.id))
			return label, oldState, newState, true
		}
		if u.online {
			oldState = "ONLINE"
			u.online = false
			newState = "STOPPED"
			p.addEventLocked(now, "WARN", fmt.Sprintf("U%d STOPPED BY OPERATOR", u.id))
		} else {
			oldState = "STOPPED"
			u.online = true
			if u.gateTarget < 20 {
				u.gateTarget = 60
			}
			newState = "ONLINE"
			p.addEventLocked(now, "INFO", fmt.Sprintf("U%d STARTED (GATE %.0f%%)", u.id, u.gateTarget))
		}
		return label, oldState, newState, true

	case "unit1_gate_down", "unit2_gate_down", "unit3_gate_down":
		idx := int(controlID[4] - '1')
		u := &p.units[idx]
		label = fmt.Sprintf("Unit %d Wicket Gate", u.id)
		oldState = fmt.Sprintf("%.0f%%", u.gateTarget)
		u.gateTarget = clamp(u.gateTarget-10, 0, 100)
		newState = fmt.Sprintf("%.0f%%", u.gateTarget)
		p.addEventLocked(now, "INFO", fmt.Sprintf("U%d GATE SET %s", u.id, newState))
		return label, oldState, newState, true

	case "unit1_gate_up", "unit2_gate_up", "unit3_gate_up":
		idx := int(controlID[4] - '1')
		u := &p.units[idx]
		label = fmt.Sprintf("Unit %d Wicket Gate", u.id)
		oldState = fmt.Sprintf("%.0f%%", u.gateTarget)
		u.gateTarget = clamp(u.gateTarget+10, 0, 100)
		newState = fmt.Sprintf("%.0f%%", u.gateTarget)
		p.addEventLocked(now, "INFO", fmt.Sprintf("U%d GATE SET %s", u.id, newState))
		return label, oldState, newState, true

	case "spillway_gate":
		label = "Spillway Gate"
		oldState = boolLabel(p.spillwayOpen, "OPEN", "CLOSED")
		p.spillwayOpen = !p.spillwayOpen
		newState = boolLabel(p.spillwayOpen, "OPEN", "CLOSED")
		sev := "INFO"
		if p.spillwayOpen {
			sev = "WARN"
		}
		p.addEventLocked(now, sev, "SPILLWAY GATE "+newState)
		return label, oldState, newState, true

	case "grid_tie":
		label = "230kV Grid Tie"
		oldState = boolLabel(p.gridTieClosed, "CLOSED", "OPEN")
		p.gridTieClosed = !p.gridTieClosed
		newState = boolLabel(p.gridTieClosed, "CLOSED", "OPEN")
		sev := "INFO"
		if !p.gridTieClosed {
			sev = "ALARM"
			p.gridBusKV = 0.0
			p.alarmActive = true
			p.alarmAcked = false
		} else {
			p.gridBusKV = 230.2
		}
		p.addEventLocked(now, sev, "230KV TIE BREAKER "+newState)
		return label, oldState, newState, true

	case "cooling_pumps":
		label = "Cooling Pumps"
		oldState = boolLabel(p.coolingOn, "ON", "OFF")
		p.coolingOn = !p.coolingOn
		newState = boolLabel(p.coolingOn, "ON", "OFF")
		sev := "INFO"
		if !p.coolingOn {
			sev = "ALARM"
			p.alarmActive = true
			p.alarmAcked = false
		}
		p.addEventLocked(now, sev, "COOLING PUMPS "+newState)
		return label, oldState, newState, true

	case "governor_mode":
		label = "Governor Mode"
		oldState = boolLabel(p.governorAuto, "AUTO", "MANUAL")
		p.governorAuto = !p.governorAuto
		newState = boolLabel(p.governorAuto, "AUTO", "MANUAL")
		p.addEventLocked(now, "INFO", "GOVERNOR MODE "+newState)
		return label, oldState, newState, true

	case "avr_mode":
		label = "AVR Excitation"
		oldState = boolLabel(p.avrAuto, "AUTO", "MANUAL")
		p.avrAuto = !p.avrAuto
		newState = boolLabel(p.avrAuto, "AUTO", "MANUAL")
		p.addEventLocked(now, "INFO", "AVR EXCITATION "+newState)
		return label, oldState, newState, true

	case "alarm_ack":
		label = "Alarm Acknowledge"
		oldState = boolLabel(p.alarmAcked, "ACKED", "UNACKED")
		p.alarmAcked = true
		p.alarmActive = false
		newState = "ACKED"
		p.addEventLocked(now, "INFO", "ALARMS ACKNOWLEDGED")
		return label, oldState, newState, true

	case "emergency_scram":
		label = "Emergency Trip"
		oldState = boolLabel(p.scramActive, "TRIPPED", "ARMED")
		p.scramActive = true
		p.alarmActive = true
		p.alarmAcked = false
		p.gridTieClosed = false
		p.gridBusKV = 0.0
		for i := range p.units {
			p.units[i].tripped = true
			p.units[i].online = false
			p.units[i].gateTarget = 0
			p.units[i].tripReason = "EMERGENCY SCRAM"
		}
		newState = "TRIPPED"
		p.addEventLocked(now, "ALARM", "EMERGENCY SCRAM ACTIVATED")
		return label, oldState, newState, true

	case "reset_trip":
		label = "Reset Trip"
		oldState = boolLabel(p.scramActive, "TRIPPED", "NORMAL")
		p.scramActive = false
		p.alarmActive = false
		p.alarmAcked = true
		for i := range p.units {
			if p.units[i].tripped {
				p.units[i].tripped = false
				p.units[i].tripReason = ""
			}
		}
		newState = "RESET"
		p.addEventLocked(now, "INFO", "TRIP LATCHES RESET")
		return label, oldState, newState, true
	}

	return "", "", "", false
}

// Snapshot returns an immutable copy of the current station state.
func (p *Plant) Snapshot() StateSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()

	snap := StateSnapshot{
		Timestamp:     p.nowFn(),
		StationName:   p.stationName,
		HeadwaterM:    p.headwaterM,
		TailwaterM:    p.tailwaterM,
		NetHeadM:      p.headwaterM - p.tailwaterM,
		GridFreqHz:    p.gridFreqHz,
		GenVoltageKV:  p.genVoltageKV,
		GridBusKV:     p.gridBusKV,
		PowerFactor:   p.powerFactor,
		SpillwayOpen:  p.spillwayOpen,
		GridTieClosed: p.gridTieClosed,
		CoolingOn:     p.coolingOn,
		GovernorAuto:  p.governorAuto,
		AVRAuto:       p.avrAuto,
		ScramActive:   p.scramActive,
		AlarmActive:   p.alarmActive,
		AlarmAcked:    p.alarmAcked,
		ActiveClients: p.activeClients,
	}
	if p.spillwayOpen {
		snap.SpillFlowCMS = SpillwayFlow
	}

	anyTrip := p.scramActive
	anyWarn := !p.coolingOn || !p.gridTieClosed

	for i, u := range p.units {
		status := "STOPPED"
		switch {
		case u.tripped:
			status = "TRIPPED"
			anyTrip = true
		case u.online && (u.statorTempC >= 105.0 || u.bearingTempC >= 70.0):
			status = "WARNING"
			anyWarn = true
		case u.online && u.rpm < SyncRPM-8.0:
			status = "STARTING"
		case u.online:
			status = "ONLINE"
		}
		snap.Units[i] = UnitSnapshot{
			ID:           u.id,
			Name:         u.name,
			Online:       u.online,
			Tripped:      u.tripped,
			Status:       status,
			GateTarget:   u.gateTarget,
			GateActual:   u.gateActual,
			RPM:          u.rpm,
			FlowCMS:      u.flowCMS,
			OutputMW:     u.outputMW,
			StatorTempC:  u.statorTempC,
			BearingTempC: u.bearingTempC,
			GovOilBar:    u.govOilBar,
			TripReason:   u.tripReason,
		}
		snap.TotalOutputMW += u.outputMW
		snap.TotalFlowCMS += u.flowCMS
	}

	switch {
	case anyTrip:
		snap.Status = "TRIPPED"
	case anyWarn:
		snap.Status = "WARNING"
	default:
		snap.Status = "NORMAL"
	}

	snap.MWHistory = make([]float64, len(p.mwHistory))
	copy(snap.MWHistory, p.mwHistory)
	snap.Events = make([]StationEvent, len(p.events))
	copy(snap.Events, p.events)

	return snap
}

func (p *Plant) addEventLocked(ts time.Time, severity, msg string) {
	p.events = append(p.events, StationEvent{
		Time:     ts,
		Severity: severity,
		Message:  msg,
	})
	if len(p.events) > EventCap {
		p.events = p.events[len(p.events)-EventCap:]
	}
}

func boolLabel(v bool, t, f string) string {
	if v {
		return t
	}
	return f
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
