package task

import (
	"bytes"
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-02"
)

const testRate = 5

func newRig(t *testing.T) *impl.FuelTransferRig {
	t.Helper()
	r := impl.NewFuelTransferRig(impl.RigConfig{HoseRate: testRate})
	if r == nil {
		t.Fatal("NewFuelTransferRig returned nil")
	}
	return r
}

func mustRegister(t *testing.T, r *impl.FuelTransferRig, id string, tankCap, reserve, fuel int) {
	t.Helper()
	if err := r.RegisterVehicle(id, tankCap, reserve, fuel); err != nil {
		t.Fatalf("RegisterVehicle(%q, %d, %d, %d) failed: %v", id, tankCap, reserve, fuel, err)
	}
}

func mustPark(t *testing.T, r *impl.FuelTransferRig, id string) {
	t.Helper()
	if err := r.ParkVehicle(id, true); err != nil {
		t.Fatalf("ParkVehicle(%q, true) failed: %v", id, err)
	}
}

func mustOpen(t *testing.T, r *impl.FuelTransferRig, fromID, toID string) impl.HosePort {
	t.Helper()
	port, err := r.OpenHose(fromID, toID)
	if err != nil {
		t.Fatalf("OpenHose(%q, %q) failed: %v", fromID, toID, err)
	}
	if port.ID == "" {
		t.Fatalf("OpenHose(%q, %q) returned an empty hose number", fromID, toID)
	}
	return port
}

func mustStart(t *testing.T, r *impl.FuelTransferRig, hoseID string) *impl.TransferSession {
	t.Helper()
	sess, err := r.StartTransfer(hoseID)
	if err != nil {
		t.Fatalf("StartTransfer(%q) failed: %v", hoseID, err)
	}
	if sess == nil {
		t.Fatalf("StartTransfer(%q) returned a nil session", hoseID)
	}
	return sess
}

func mustTick(t *testing.T, r *impl.FuelTransferRig, sessionID string, ticks int) impl.TickResult {
	t.Helper()
	res, err := r.TickTransfer(sessionID, ticks)
	if err != nil {
		t.Fatalf("TickTransfer(%q, %d) failed: %v", sessionID, ticks, err)
	}
	return res
}

func mustStats(t *testing.T, r *impl.FuelTransferRig, sessionID string) impl.SessionStats {
	t.Helper()
	st, err := r.Stats(sessionID)
	if err != nil {
		t.Fatalf("Stats(%q) failed: %v", sessionID, err)
	}
	return st
}

// mustPair registers a parked source and a parked receiver and reports their
// ids in that order.
func mustPair(t *testing.T, r *impl.FuelTransferRig, sourceCap, sourceFuel, receiverCap, receiverFuel int) (string, string) {
	t.Helper()
	mustRegister(t, r, "truck-a", sourceCap, 5, sourceFuel)
	mustRegister(t, r, "truck-b", receiverCap, 0, receiverFuel)
	mustPark(t, r, "truck-a")
	mustPark(t, r, "truck-b")
	return "truck-a", "truck-b"
}

func TestOpenHoseRequiresBothParked(t *testing.T) {
	r := newRig(t)
	mustRegister(t, r, "truck-a", 100, 5, 30)
	mustRegister(t, r, "truck-b", 100, 0, 10)

	if _, err := r.OpenHose("truck-a", "truck-b"); !errors.Is(err, impl.ErrNotParked) {
		t.Fatalf("OpenHose with both vehicles unlocked error = %v, want ErrNotParked", err)
	}
	mustPark(t, r, "truck-a")
	if _, err := r.OpenHose("truck-a", "truck-b"); !errors.Is(err, impl.ErrNotParked) {
		t.Fatalf("OpenHose with an unlocked receiver error = %v, want ErrNotParked", err)
	}
	if err := r.ParkVehicle("truck-a", false); err != nil {
		t.Fatalf("ParkVehicle(truck-a, false) failed: %v", err)
	}
	mustPark(t, r, "truck-b")
	if _, err := r.OpenHose("truck-a", "truck-b"); !errors.Is(err, impl.ErrNotParked) {
		t.Fatalf("OpenHose with an unlocked source error = %v, want ErrNotParked", err)
	}

	mustPark(t, r, "truck-a")
	port := mustOpen(t, r, "truck-a", "truck-b")
	if port.FromID != "truck-a" || port.ToID != "truck-b" {
		t.Fatalf("port = %+v, want truck-a -> truck-b", port)
	}
	if port.State != impl.HoseAttached {
		t.Fatalf("port state = %q, want %q", port.State, impl.HoseAttached)
	}
	sess := mustStart(t, r, port.ID)
	if sess.HoseID != port.ID {
		t.Fatalf("session hose = %q, want %q", sess.HoseID, port.ID)
	}
	if sess.Transferred != 0 || sess.Truncated != 0 {
		t.Fatalf("fresh session = %+v, want empty totals", sess)
	}
}

func TestOpenHoseRejectsSameVehicle(t *testing.T) {
	r := newRig(t)
	mustRegister(t, r, "truck-a", 100, 5, 30)
	mustPark(t, r, "truck-a")

	if _, err := r.OpenHose("truck-a", "truck-a"); !errors.Is(err, impl.ErrSameVehicle) {
		t.Fatalf("OpenHose on one vehicle error = %v, want ErrSameVehicle", err)
	}
	if _, err := r.OpenHose("truck-a", "truck-missing"); !errors.Is(err, impl.ErrVehicleUnknown) {
		t.Fatalf("OpenHose with an unknown receiver error = %v, want ErrVehicleUnknown", err)
	}
	if _, err := r.OpenHose("truck-missing", "truck-a"); !errors.Is(err, impl.ErrVehicleUnknown) {
		t.Fatalf("OpenHose with an unknown source error = %v, want ErrVehicleUnknown", err)
	}
	if _, err := r.StartTransfer("hose-missing"); !errors.Is(err, impl.ErrHoseUnknown) {
		t.Fatalf("StartTransfer on an unknown hose error = %v, want ErrHoseUnknown", err)
	}
}

func TestOpenHoseRejectsFullReceiver(t *testing.T) {
	r := newRig(t)
	mustRegister(t, r, "truck-a", 100, 5, 30)
	mustRegister(t, r, "truck-b", 40, 0, 40)
	mustPark(t, r, "truck-a")
	mustPark(t, r, "truck-b")

	if _, err := r.OpenHose("truck-a", "truck-b"); !errors.Is(err, impl.ErrTankFull) {
		t.Fatalf("OpenHose into a full tank error = %v, want ErrTankFull", err)
	}

	mustRegister(t, r, "truck-c", 100, 0, 0)
	mustPark(t, r, "truck-c")
	port := mustOpen(t, r, "truck-a", "truck-c")
	sess := mustStart(t, r, port.ID)
	res := mustTick(t, r, sess.ID, 1)
	if res.Moved != testRate || res.ToFuel != testRate {
		t.Fatalf("tick after a refused opening = %+v, want %d points moved into an empty tank", res, testRate)
	}
	if st := mustStats(t, r, sess.ID); st.Transferred != testRate || st.Truncated != 0 {
		t.Fatalf("Stats after a refused opening = %+v, want only the healthy transfer on record", st)
	}
}

func TestStartTransferThenTickPerRate(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 100, 30, 100, 10)
	port := mustOpen(t, r, fromID, toID)
	sess := mustStart(t, r, port.ID)

	if sess.State != impl.SessionFlowing {
		t.Fatalf("new session state = %q, want %q", sess.State, impl.SessionFlowing)
	}
	if sess.FromID != fromID || sess.ToID != toID {
		t.Fatalf("session = %+v, want %s -> %s", sess, fromID, toID)
	}

	res := mustTick(t, r, sess.ID, 2)
	if res.Ticks != 2 || res.Moved != 2*testRate || res.Truncated != 0 {
		t.Fatalf("two-tick result = %+v, want %d points moved without truncation", res, 2*testRate)
	}
	if res.FromFuel != 30-2*testRate || res.ToFuel != 10+2*testRate {
		t.Fatalf("tank readings = %d/%d, want %d/%d", res.FromFuel, res.ToFuel, 30-2*testRate, 10+2*testRate)
	}
	if res.State != impl.SessionFlowing {
		t.Fatalf("session state after two ticks = %q, want %q", res.State, impl.SessionFlowing)
	}
	st := mustStats(t, r, sess.ID)
	if st.Transferred != 2*testRate || st.Truncated != 0 || st.Ticks != 2 {
		t.Fatalf("Stats after two ticks = %+v, want %d points over 2 ticks", st, 2*testRate)
	}

	one := mustTick(t, r, sess.ID, 1)
	if one.Moved != testRate || one.FromFuel != 30-3*testRate || one.ToFuel != 10+3*testRate {
		t.Fatalf("single-tick result = %+v, want one rated flow %d", one, testRate)
	}
	if st := mustStats(t, r, sess.ID); st.Transferred != 3*testRate || st.Ticks != 3 {
		t.Fatalf("Stats after three ticks = %+v, want %d points over 3 ticks", st, 3*testRate)
	}
}

func TestTickUnknownSessionRejected(t *testing.T) {
	r := newRig(t)
	if _, err := r.TickTransfer("sess-missing", 1); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("TickTransfer on an unknown session error = %v, want ErrSessionUnknown", err)
	}
	if _, err := r.Stats("sess-missing"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("Stats on an unknown session error = %v, want ErrSessionUnknown", err)
	}
	if err := r.StopTransfer("sess-missing"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("StopTransfer on an unknown session error = %v, want ErrSessionUnknown", err)
	}
	if _, err := r.ResumeSession("sess-missing"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("ResumeSession on an unknown session error = %v, want ErrSessionUnknown", err)
	}
	if err := r.CloseHose("hose-missing"); !errors.Is(err, impl.ErrHoseUnknown) {
		t.Fatalf("CloseHose on an unknown hose error = %v, want ErrHoseUnknown", err)
	}
}

func TestSecondSessionOnSameHoseBusy(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 100, 40, 100, 0)
	port := mustOpen(t, r, fromID, toID)
	first := mustStart(t, r, port.ID)
	mustTick(t, r, first.ID, 1)

	if _, err := r.StartTransfer(port.ID); !errors.Is(err, impl.ErrHoseBusy) {
		t.Fatalf("second StartTransfer on a busy hose error = %v, want ErrHoseBusy", err)
	}

	res := mustTick(t, r, first.ID, 1)
	if res.Moved != testRate {
		t.Fatalf("first session tick after the refused start = %+v, want %d points", res, testRate)
	}
	if st := mustStats(t, r, first.ID); st.Transferred != 2*testRate {
		t.Fatalf("Stats after the refused start = %+v, want %d points", st, 2*testRate)
	}
}

func TestTickStopsAtFullTank(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 100, 60, 30, 25)
	port := mustOpen(t, r, fromID, toID)
	sess := mustStart(t, r, port.ID)

	res := mustTick(t, r, sess.ID, 1)
	if res.Moved != testRate || res.Truncated != 0 {
		t.Fatalf("filling tick = %+v, want exactly %d points", res, testRate)
	}
	if res.ToFuel != 30 || res.FromFuel != 55 {
		t.Fatalf("tank readings = %d/%d, want 55/30", res.FromFuel, res.ToFuel)
	}
	if res.State != impl.SessionCompleted {
		t.Fatalf("session state after filling the receiver = %q, want %q", res.State, impl.SessionCompleted)
	}

	if _, err := r.TickTransfer(sess.ID, 1); !errors.Is(err, impl.ErrTankFull) {
		t.Fatalf("tick into a full tank error = %v, want ErrTankFull", err)
	}
	st := mustStats(t, r, sess.ID)
	if st.Transferred != testRate || st.Truncated != 0 || st.State != impl.SessionCompleted {
		t.Fatalf("Stats after the full-tank rejection = %+v, want the filled totals unchanged", st)
	}
}

func TestReserveLineKeepsRemainder(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 50, 9, 100, 0)
	port := mustOpen(t, r, fromID, toID)
	sess := mustStart(t, r, port.ID)

	res := mustTick(t, r, sess.ID, 1)
	if res.Moved != 4 {
		t.Fatalf("tick below the rated flow = %+v, want 4 points, the volume above the reserve line", res)
	}
	if res.FromFuel != 5 {
		t.Fatalf("source fuel = %d, want the reserve line 5 kept in the tank", res.FromFuel)
	}
	if res.ToFuel != 4 || res.Truncated != 0 {
		t.Fatalf("tick result = %+v, want 4 points received and no truncation", res)
	}
	if res.State != impl.SessionFlowing {
		t.Fatalf("session state = %q, want the session to stay %q", res.State, impl.SessionFlowing)
	}
	if st := mustStats(t, r, sess.ID); st.Transferred != 4 || st.Truncated != 0 {
		t.Fatalf("Stats = %+v, want 4 points moved and no truncation", st)
	}
}

func TestStopAndResumeKeepsProgress(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 100, 40, 200, 0)
	port := mustOpen(t, r, fromID, toID)
	sess := mustStart(t, r, port.ID)
	mustTick(t, r, sess.ID, 2)

	if err := r.StopTransfer(sess.ID); err != nil {
		t.Fatalf("StopTransfer failed: %v", err)
	}
	st := mustStats(t, r, sess.ID)
	if st.Transferred != 2*testRate || st.State != impl.SessionAttached {
		t.Fatalf("Stats after StopTransfer = %+v, want %d points kept and phase %q", st, 2*testRate, impl.SessionAttached)
	}

	resumed, err := r.ResumeSession(sess.ID)
	if err != nil {
		t.Fatalf("ResumeSession failed: %v", err)
	}
	if resumed.Transferred != 2*testRate || resumed.State != impl.SessionFlowing {
		t.Fatalf("resumed session = %+v, want %d points kept and phase %q", resumed, 2*testRate, impl.SessionFlowing)
	}
	again, err := r.ResumeSession(sess.ID)
	if err != nil {
		t.Fatalf("second ResumeSession failed: %v", err)
	}
	if again.Transferred != 2*testRate {
		t.Fatalf("second ResumeSession volume = %d, want the progress to stay at %d", again.Transferred, 2*testRate)
	}

	res := mustTick(t, r, sess.ID, 1)
	if res.Moved != testRate || res.FromFuel != 40-3*testRate || res.ToFuel != 3*testRate {
		t.Fatalf("tick after resume = %+v, want the flow to continue without rolling back", res)
	}
}

func TestPausedSessionRejectsTick(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 100, 40, 200, 0)
	port := mustOpen(t, r, fromID, toID)
	sess := mustStart(t, r, port.ID)
	mustTick(t, r, sess.ID, 1)
	if err := r.StopTransfer(sess.ID); err != nil {
		t.Fatalf("StopTransfer failed: %v", err)
	}

	if _, err := r.TickTransfer(sess.ID, 1); !errors.Is(err, impl.ErrSessionPaused) {
		t.Fatalf("tick on a stopped session error = %v, want ErrSessionPaused", err)
	}
	if st := mustStats(t, r, sess.ID); st.Transferred != testRate || st.State != impl.SessionAttached {
		t.Fatalf("Stats after the refused tick = %+v, want the stopped totals unchanged", st)
	}

	if _, err := r.ResumeSession(sess.ID); err != nil {
		t.Fatalf("ResumeSession failed: %v", err)
	}
	res := mustTick(t, r, sess.ID, 1)
	if res.Moved != testRate || res.ToFuel != 2*testRate {
		t.Fatalf("tick after resume = %+v, want the flow to continue", res)
	}
}

func TestCloseHoseAbortsSession(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 100, 40, 200, 0)
	port := mustOpen(t, r, fromID, toID)
	sess := mustStart(t, r, port.ID)
	mustTick(t, r, sess.ID, 1)

	if err := r.CloseHose(port.ID); err != nil {
		t.Fatalf("CloseHose failed: %v", err)
	}
	st := mustStats(t, r, sess.ID)
	if st.State != impl.SessionAborted {
		t.Fatalf("session state after CloseHose = %q, want %q", st.State, impl.SessionAborted)
	}
	if st.Transferred != testRate || st.Truncated != 0 {
		t.Fatalf("Stats after CloseHose = %+v, want the %d transferred points kept", st, testRate)
	}

	if _, err := r.TickTransfer(sess.ID, 1); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("tick on an aborted session error = %v, want ErrSessionClosed", err)
	}
	if _, err := r.ResumeSession(sess.ID); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("resume of an aborted session error = %v, want ErrSessionClosed", err)
	}
	if st := mustStats(t, r, sess.ID); st.Transferred != testRate {
		t.Fatalf("Stats after refused revive = %+v, want the volume counted once", st)
	}
	if err := r.CloseHose(port.ID); err != nil {
		t.Fatalf("repeated CloseHose failed: %v", err)
	}
	if st := mustStats(t, r, sess.ID); st.Transferred != testRate {
		t.Fatalf("Stats after repeated CloseHose = %+v, want the volume counted once", st)
	}
}

func TestMultiTickStopsAtReserveLine(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 100, 20, 200, 0)
	port := mustOpen(t, r, fromID, toID)
	sess := mustStart(t, r, port.ID)

	res, err := r.TickTransfer(sess.ID, 10)
	if !errors.Is(err, impl.ErrReserveLock) {
		t.Fatalf("ten-tick run into the reserve line error = %v, want ErrReserveLock", err)
	}
	if res.Ticks != 3 || res.Moved != 15 {
		t.Fatalf("ten-tick run = %+v, want 3 committed ticks moving 15 points", res)
	}
	if res.FromFuel != 5 || res.ToFuel != 15 || res.Truncated != 0 {
		t.Fatalf("ten-tick readings = %+v, want the source held at the reserve line 5", res)
	}
	if st := mustStats(t, r, sess.ID); st.Transferred != 15 || st.Truncated != 0 {
		t.Fatalf("Stats after the ten-tick run = %+v, want 15 points and no truncation", st)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 100, 30, 100, 10)
	port := mustOpen(t, r, fromID, toID)
	sess := mustStart(t, r, port.ID)
	mustTick(t, r, sess.ID, 2)

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := r.Restore([]byte("{broken")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of damaged data error = %v, want ErrInvalidSnapshot", err)
	}
	after, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after a refused Restore failed: %v", err)
	}
	if !bytes.Equal(data, after) {
		t.Fatalf("a refused Restore changed the live state: %s", after)
	}

	other := impl.NewFuelTransferRig(impl.RigConfig{HoseRate: 99})
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore into a fresh rig failed: %v", err)
	}
	st := mustStats(t, other, sess.ID)
	if st.Transferred != 2*testRate || st.Truncated != 0 || st.State != impl.SessionFlowing {
		t.Fatalf("restored Stats = %+v, want %d points in phase %q", st, 2*testRate, impl.SessionFlowing)
	}
	if err := other.Restore(data); err != nil {
		t.Fatalf("second Restore of the same snapshot failed: %v", err)
	}
	if again := mustStats(t, other, sess.ID); again != st {
		t.Fatalf("second Restore changed the state: %+v, want %+v", again, st)
	}

	res := mustTick(t, other, sess.ID, 1)
	if res.Moved != testRate {
		t.Fatalf("tick after Restore = %+v, want one rated flow of %d", res, testRate)
	}
	if res.FromFuel != 30-3*testRate || res.ToFuel != 10+3*testRate {
		t.Fatalf("tank readings after Restore = %d/%d, want %d/%d", res.FromFuel, res.ToFuel, 30-3*testRate, 10+3*testRate)
	}
}

func TestConcurrentTicksStayConsistent(t *testing.T) {
	r := newRig(t)
	fromID, toID := mustPair(t, r, 200, 100, 400, 0)
	port := mustOpen(t, r, fromID, toID)
	sess := mustStart(t, r, port.ID)

	const workers = 8
	start := make(chan struct{})
	results := make(chan impl.TickResult, workers)
	failures := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			res, err := r.TickTransfer(sess.ID, 1)
			if err != nil {
				failures <- err
				return
			}
			runtime.Gosched()
			results <- res
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(failures)

	committed := 0
	moved := 0
	for res := range results {
		committed++
		if res.Moved != testRate {
			t.Fatalf("concurrent tick moved %d points, want one rated flow of %d", res.Moved, testRate)
		}
		moved += res.Moved
	}
	for err := range failures {
		if !errors.Is(err, impl.ErrSessionBusy) {
			t.Fatalf("concurrent tick failed with an unexpected error: %v", err)
		}
	}
	if committed == 0 {
		t.Fatal("no concurrent tick committed any oil")
	}
	if moved != committed*testRate {
		t.Fatalf("committed volume %d does not match %d ticks of %d", moved, committed, testRate)
	}

	st := mustStats(t, r, sess.ID)
	if st.Transferred != moved {
		t.Fatalf("Stats after concurrent ticks = %+v, want %d points on record", st, moved)
	}

	last := mustTick(t, r, sess.ID, 1)
	wantFrom := 100 - moved - testRate
	wantTo := moved + testRate
	if last.FromFuel != wantFrom || last.ToFuel != wantTo {
		t.Fatalf("tank readings after concurrent ticks = %d/%d, want %d/%d", last.FromFuel, last.ToFuel, wantFrom, wantTo)
	}
	if last.FromFuel+last.ToFuel != 100 {
		t.Fatalf("oil is not conserved: %d + %d != 100", last.FromFuel, last.ToFuel)
	}
}

func TestRegisterAndParkValidation(t *testing.T) {
	r := newRig(t)
	bad := []struct {
		id                     string
		tankCap, reserve, fuel int
	}{
		{"", 50, 5, 10},
		{"truck-a", 0, 0, 0},
		{"truck-a", 50, 60, 10},
		{"truck-a", 50, 5, 60},
		{"truck-a", 50, 5, -1},
	}
	for _, c := range bad {
		if err := r.RegisterVehicle(c.id, c.tankCap, c.reserve, c.fuel); !errors.Is(err, impl.ErrInvalidVehicle) {
			t.Fatalf("RegisterVehicle(%q, %d, %d, %d) error = %v, want ErrInvalidVehicle", c.id, c.tankCap, c.reserve, c.fuel, err)
		}
	}
	if err := r.ParkVehicle("truck-a", true); !errors.Is(err, impl.ErrVehicleUnknown) {
		t.Fatalf("ParkVehicle on an unknown vehicle error = %v, want ErrVehicleUnknown", err)
	}

	mustRegister(t, r, "truck-a", 50, 5, 10)
	if err := r.RegisterVehicle("truck-a", 50, 5, 30); !errors.Is(err, impl.ErrVehicleExists) {
		t.Fatalf("repeated RegisterVehicle error = %v, want ErrVehicleExists", err)
	}
	mustPark(t, r, "truck-a")
	mustRegister(t, r, "truck-c", 50, 0, 0)
	mustPark(t, r, "truck-c")
	port := mustOpen(t, r, "truck-a", "truck-c")
	sess := mustStart(t, r, port.ID)
	res := mustTick(t, r, sess.ID, 1)
	if res.FromFuel != 5 || res.Moved != 5 {
		t.Fatalf("tick after a refused re-registration = %+v, want the stored load of 10 points", res)
	}
}
