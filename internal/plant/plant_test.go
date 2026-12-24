package plant

import (
	"math"
	"testing"
)

func TestInitialRealisticTelemetry(t *testing.T) {
	p := New()
	s := p.Snapshot()

	if s.Status != "NORMAL" {
		t.Fatalf("expected NORMAL status, got %s", s.Status)
	}
	if s.TotalOutputMW < 90 || s.TotalOutputMW > 115 {
		t.Fatalf("expected realistic initial output ~100 MW, got %.2f MW", s.TotalOutputMW)
	}
	if math.Abs(s.NetHeadM-46.2) > 0.2 {
		t.Fatalf("expected net head ~46.2 m, got %.2f m", s.NetHeadM)
	}
	if math.Abs(s.GridFreqHz-60.0) > 0.1 {
		t.Fatalf("expected grid freq ~60 Hz, got %.3f Hz", s.GridFreqHz)
	}
	if math.Abs(s.GenVoltageKV-13.8) > 0.2 {
		t.Fatalf("expected gen voltage ~13.8 kV, got %.2f kV", s.GenVoltageKV)
	}
	if s.GridBusKV < 228 || s.GridBusKV > 232 {
		t.Fatalf("expected grid bus ~230 kV, got %.2f kV", s.GridBusKV)
	}
	for i, u := range s.Units {
		if u.Status != "ONLINE" {
			t.Fatalf("unit %d expected ONLINE, got %s", i+1, u.Status)
		}
		if math.Abs(u.RPM-180.0) > 1.0 {
			t.Fatalf("unit %d expected 180 RPM, got %.2f", i+1, u.RPM)
		}
		if u.StatorTempC < 60 || u.StatorTempC > 95 {
			t.Fatalf("unit %d stator temp out of normal range: %.1f", i+1, u.StatorTempC)
		}
		if u.BearingTempC < 40 || u.BearingTempC > 65 {
			t.Fatalf("unit %d bearing temp out of normal range: %.1f", i+1, u.BearingTempC)
		}
		if u.GovOilBar < 100 || u.GovOilBar > 150 {
			t.Fatalf("unit %d gov oil out of normal range: %.1f", i+1, u.GovOilBar)
		}
	}
	if len(s.MWHistory) != HistoryCap {
		t.Fatalf("expected %d MW history points, got %d", HistoryCap, len(s.MWHistory))
	}
}

func TestGateAdjustmentChangesMWAndFlow(t *testing.T) {
	p := New()
	before := p.Snapshot().Units[0]

	_, oldSt, newSt, ok := p.ApplyControl("unit1_gate_down")
	if !ok {
		t.Fatal("expected unit1_gate_down control to succeed")
	}
	if oldSt != "82%" || newSt != "72%" {
		t.Fatalf("unexpected gate transition: %s -> %s", oldSt, newSt)
	}
	for i := 0; i < 5; i++ {
		p.Tick()
	}
	after := p.Snapshot().Units[0]
	if after.FlowCMS >= before.FlowCMS {
		t.Fatalf("expected flow to decrease: before=%.2f after=%.2f", before.FlowCMS, after.FlowCMS)
	}
	if after.OutputMW >= before.OutputMW {
		t.Fatalf("expected output MW to decrease: before=%.2f after=%.2f", before.OutputMW, after.OutputMW)
	}
}

func TestCoolingPumpOffRaisesTempsAndTrips(t *testing.T) {
	p := New()
	initial := p.Snapshot().Units[0]

	_, oldSt, newSt, ok := p.ApplyControl("cooling_pumps")
	if !ok || oldSt != "ON" || newSt != "OFF" {
		t.Fatalf("expected cooling ON -> OFF, got ok=%v %s -> %s", ok, oldSt, newSt)
	}

	for i := 0; i < 10; i++ {
		p.Tick()
	}
	mid := p.Snapshot().Units[0]
	if mid.StatorTempC <= initial.StatorTempC || mid.BearingTempC <= initial.BearingTempC {
		t.Fatalf("expected temps to climb with cooling off: stator %.1f->%.1f bearing %.1f->%.1f",
			initial.StatorTempC, mid.StatorTempC, initial.BearingTempC, mid.BearingTempC)
	}

	for i := 0; i < 40; i++ {
		p.Tick()
	}
	tripped := p.Snapshot().Units[0]
	if !tripped.Tripped {
		t.Fatalf("expected unit 1 to trip on overtemp (stator=%.1f bearing=%.1f)",
			tripped.StatorTempC, tripped.BearingTempC)
	}
}

func TestEmergencyScramAndReset(t *testing.T) {
	p := New()
	_, _, newSt, ok := p.ApplyControl("emergency_scram")
	if !ok || newSt != "TRIPPED" {
		t.Fatalf("expected scram TRIPPED, got ok=%v %s", ok, newSt)
	}

	s := p.Snapshot()
	if s.Status != "TRIPPED" || !s.ScramActive || s.GridTieClosed {
		t.Fatalf("unexpected state after scram: status=%s scram=%v gridTie=%v",
			s.Status, s.ScramActive, s.GridTieClosed)
	}
	for i := range s.Units {
		if !s.Units[i].Tripped || s.Units[i].Online {
			t.Fatalf("unit %d should be tripped and offline after scram", i+1)
		}
	}

	// Unit start should be blocked while SCRAM is latched.
	_, _, blockedState, _ := p.ApplyControl("unit1_toggle")
	if blockedState != "TRIPPED (SCRAM LATCHED)" {
		t.Fatalf("expected unit1_toggle blocked by SCRAM, got %q", blockedState)
	}

	// Reset trip restores ability to start units.
	p.ApplyControl("reset_trip")
	p.ApplyControl("grid_tie")
	_, _, started, _ := p.ApplyControl("unit1_toggle")
	if started != "ONLINE" {
		t.Fatalf("expected unit1 to start after reset, got %q", started)
	}
	for i := 0; i < 15; i++ {
		p.Tick()
	}
	s2 := p.Snapshot()
	if !s2.Units[0].Online || s2.Units[0].OutputMW <= 5 {
		t.Fatalf("expected unit1 generating power after restart, online=%v mw=%.2f",
			s2.Units[0].Online, s2.Units[0].OutputMW)
	}
}

func TestSpillwayAndSwitches(t *testing.T) {
	p := New()
	_, oldSt, newSt, ok := p.ApplyControl("spillway_gate")
	if !ok || oldSt != "CLOSED" || newSt != "OPEN" {
		t.Fatalf("expected spillway CLOSED -> OPEN, got ok=%v %s -> %s", ok, oldSt, newSt)
	}
	s := p.Snapshot()
	if !s.SpillwayOpen || s.SpillFlowCMS != SpillwayFlow {
		t.Fatalf("expected spillway flow %.0f, got open=%v flow=%.0f", SpillwayFlow, s.SpillwayOpen, s.SpillFlowCMS)
	}
	if _, _, _, ok := p.ApplyControl("nonexistent_control"); ok {
		t.Fatal("expected unknown control to return ok=false")
	}
}
