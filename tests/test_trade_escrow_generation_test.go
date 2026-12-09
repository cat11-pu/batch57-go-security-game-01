package task

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-17"
)

func testConfig() impl.Config {
	return impl.Config{MaxPlayers: 16, MaxOffers: 4096, MaxUnits: 1000, MaxEscrow: 1 << 20}
}

func newTestEscrow(t *testing.T, cfg impl.Config) *impl.Escrow {
	t.Helper()
	g, err := impl.NewEscrow(cfg)
	if err != nil {
		t.Fatalf("NewEscrow failed: %v", err)
	}
	if g == nil {
		t.Fatal("NewEscrow returned nil")
	}
	return g
}

func mustPlayer(t *testing.T, g *impl.Escrow, name string, slots int) {
	t.Helper()
	if err := g.RegisterPlayer(name, slots); err != nil {
		t.Fatalf("RegisterPlayer(%q, %d) failed: %v", name, slots, err)
	}
}

func mustGrant(t *testing.T, g *impl.Escrow, name string, units int) {
	t.Helper()
	if err := g.Grant(name, units); err != nil {
		t.Fatalf("Grant(%q, %d) failed: %v", name, units, err)
	}
}

func mustDeposit(t *testing.T, g *impl.Escrow, player string, generation, round uint64, units int) uint64 {
	t.Helper()
	id, err := g.Deposit(player, generation, round, units)
	if err != nil {
		t.Fatalf("Deposit(%q, %d, %d, %d) failed: %v", player, generation, round, units, err)
	}
	return id
}

func mustPlayerInfo(t *testing.T, g *impl.Escrow, name string) impl.PlayerInfo {
	t.Helper()
	info, err := g.PlayerInfo(name)
	if err != nil {
		t.Fatalf("PlayerInfo(%q) failed: %v", name, err)
	}
	return info
}

func mustOfferInfo(t *testing.T, g *impl.Escrow, id uint64) impl.OfferInfo {
	t.Helper()
	info, err := g.OfferInfo(id)
	if err != nil {
		t.Fatalf("OfferInfo(%d) failed: %v", id, err)
	}
	return info
}

func decodeRaw(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	return raw
}

func encodeRaw(t *testing.T, raw map[string]interface{}) []byte {
	t.Helper()
	out, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("encode snapshot: %v", err)
	}
	return out
}

func playersAt(raw map[string]interface{}) []interface{} {
	return raw["players"].([]interface{})
}

func playerAt(raw map[string]interface{}, i int) map[string]interface{} {
	return playersAt(raw)[i].(map[string]interface{})
}

func offersAt(raw map[string]interface{}, i int) []interface{} {
	return playerAt(raw, i)["offers"].([]interface{})
}

func offerAt(raw map[string]interface{}, player, offer int) map[string]interface{} {
	return offersAt(raw, player)[offer].(map[string]interface{})
}

func TestNewEscrowRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxPlayers: -1, MaxOffers: 1, MaxUnits: 1, MaxEscrow: 1},
		{MaxPlayers: 1, MaxOffers: 0, MaxUnits: 1, MaxEscrow: 1},
		{MaxPlayers: 1, MaxOffers: 1, MaxUnits: 0, MaxEscrow: 1},
		{MaxPlayers: 1, MaxOffers: 1, MaxUnits: 1, MaxEscrow: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewEscrow(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
	g, err := impl.NewEscrow(testConfig())
	if err != nil || g == nil {
		t.Fatalf("valid config rejected: g=%v err=%v", g, err)
	}
	if stats := g.Stats(); stats.Players != 0 || stats.ActiveOffers != 0 || stats.EscrowedUnits != 0 {
		t.Fatalf("new escrow is not empty: %+v", stats)
	}
}

func TestRegisterPlayerRejectsBlankZeroAndDuplicate(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	if err := g.RegisterPlayer("", 8); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank name: got %v", err)
	}
	if err := g.RegisterPlayer("alice", 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero slots: got %v", err)
	}
	if err := g.RegisterPlayer("alice", -3); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative slots: got %v", err)
	}
	mustPlayer(t, g, "alice", 8)
	if err := g.RegisterPlayer("alice", 2); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("duplicate: got %v", err)
	}
	info := mustPlayerInfo(t, g, "alice")
	if info.Slots != 8 || info.Held != 0 || info.Escrowed != 0 || info.Free != 8 || info.Generation != 0 || info.Offers != 0 {
		t.Fatalf("unexpected player info: %+v", info)
	}
	if stats := g.Stats(); stats.Players != 1 || stats.Rejected != 4 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestRegisterPlayerCapacityExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 2
	g := newTestEscrow(t, cfg)
	mustPlayer(t, g, "a", 4)
	mustPlayer(t, g, "b", 4)
	if err := g.RegisterPlayer("c", 4); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("third player: got %v", err)
	}
	if err := g.RegisterPlayer("a", 9); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("duplicate before capacity: got %v", err)
	}
	if _, err := g.PlayerInfo("c"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("PlayerInfo(c): got %v", err)
	}
	if stats := g.Stats(); stats.Players != 2 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestGrantRespectsSlotsIncludingEscrow(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 4)
	mustGrant(t, g, "a", 6)
	if err := g.Grant("a", 1); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("overflowing grant: got %v", err)
	}
	mustPlayer(t, g, "b", 10)
	mustGrant(t, g, "b", 5)
	mustDeposit(t, g, "b", 0, 1, 3)
	if err := g.Grant("b", 6); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("grant ignoring escrow: got %v", err)
	}
	mustGrant(t, g, "b", 5)
	bInfo := mustPlayerInfo(t, g, "b")
	if bInfo.Held != 7 || bInfo.Escrowed != 3 || bInfo.Free != 0 {
		t.Fatalf("b info: %+v", bInfo)
	}
	aInfo := mustPlayerInfo(t, g, "a")
	if aInfo.Held != 10 || aInfo.Free != 0 {
		t.Fatalf("a info: %+v", aInfo)
	}
	if stats := g.Stats(); stats.Granted != 4 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestGrantRejectsUnknownPlayerAndInvalidUnits(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	if err := g.Grant("ghost", 1); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("unknown player: got %v", err)
	}
	mustPlayer(t, g, "a", 5)
	if err := g.Grant("a", 0); !errors.Is(err, impl.ErrInvalidUnits) {
		t.Fatalf("zero units: got %v", err)
	}
	if err := g.Grant("a", -2); !errors.Is(err, impl.ErrInvalidUnits) {
		t.Fatalf("negative units: got %v", err)
	}
	if info := mustPlayerInfo(t, g, "a"); info.Held != 0 {
		t.Fatalf("held changed: %+v", info)
	}
	if stats := g.Stats(); stats.Granted != 0 || stats.Rejected != 3 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestDepositRequiresHeldItems(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 3)
	if _, err := g.Deposit("a", 0, 1, 4); !errors.Is(err, impl.ErrInsufficientItems) {
		t.Fatalf("deposit beyond held: got %v", err)
	}
	id1 := mustDeposit(t, g, "a", 0, 1, 3)
	mustGrant(t, g, "a", 2)
	if _, err := g.Deposit("a", 0, 2, 3); !errors.Is(err, impl.ErrInsufficientItems) {
		t.Fatalf("deposit beyond held again: got %v", err)
	}
	id2 := mustDeposit(t, g, "a", 0, 2, 2)
	if id2 <= id1 {
		t.Fatalf("offer ids not increasing: %d then %d", id1, id2)
	}
	info := mustPlayerInfo(t, g, "a")
	if info.Held != 0 || info.Escrowed != 5 || info.Free != 5 || info.Offers != 2 {
		t.Fatalf("player info: %+v", info)
	}
	stats := g.Stats()
	if stats.Deposited != 2 || stats.ActiveOffers != 2 || stats.EscrowedUnits != 5 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestDepositRejectsUnknownPlayer(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	if _, err := g.Deposit("ghost", 0, 1, 1); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("unknown player: got %v", err)
	}
	if stats := g.Stats(); stats.Deposited != 0 || stats.ActiveOffers != 0 || stats.Rejected != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestDepositRejectsStaleGeneration(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 5)
	if _, err := g.Deposit("a", 1, 1, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("future generation: got %v", err)
	}
	mustDeposit(t, g, "a", 0, 1, 1)
	if err := g.AdvanceGeneration("a", 3); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := g.Deposit("a", 0, 1, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation after advance: got %v", err)
	}
	if _, err := g.Deposit("a", 2, 1, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("below current generation: got %v", err)
	}
	mustDeposit(t, g, "a", 3, 1, 1)
	info := mustPlayerInfo(t, g, "a")
	if info.Held != 4 || info.Escrowed != 1 || info.Generation != 3 {
		t.Fatalf("player info: %+v", info)
	}
	stats := g.Stats()
	if stats.VoidedOffers != 1 || stats.GenerationHops != 1 || stats.Deposited != 2 || stats.Rejected != 3 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestDepositRejectsInvalidUnitsAndRound(t *testing.T) {
	cfg := testConfig()
	cfg.MaxUnits = 5
	g := newTestEscrow(t, cfg)
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 10)
	for _, units := range []int{0, -1, 6} {
		if _, err := g.Deposit("a", 0, 1, units); !errors.Is(err, impl.ErrInvalidUnits) {
			t.Fatalf("units=%d: expected ErrInvalidUnits, got %v", units, err)
		}
	}
	if _, err := g.Deposit("a", 0, 0, 1); !errors.Is(err, impl.ErrInvalidRound) {
		t.Fatalf("round zero: got %v", err)
	}
	mustDeposit(t, g, "a", 0, 1, 5)
	info := mustPlayerInfo(t, g, "a")
	if info.Held != 5 || info.Escrowed != 5 {
		t.Fatalf("player info: %+v", info)
	}
	if stats := g.Stats(); stats.Rejected != 4 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestDepositOfferTableCapacityExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxOffers = 2
	g := newTestEscrow(t, cfg)
	for _, name := range []string{"a", "b", "c"} {
		mustPlayer(t, g, name, 10)
		mustGrant(t, g, name, 10)
	}
	idA := mustDeposit(t, g, "a", 0, 1, 1)
	mustDeposit(t, g, "b", 0, 1, 1)
	if _, err := g.Deposit("c", 0, 2, 1); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("offer table full: got %v", err)
	}
	if _, err := g.Deposit("b", 0, 2, 1); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("offer table full for existing player: got %v", err)
	}
	if err := g.Cancel(idA); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	mustDeposit(t, g, "c", 0, 2, 1)
	stats := g.Stats()
	if stats.ActiveOffers != 2 || stats.EscrowedUnits != 2 || stats.Deposited != 3 || stats.Cancelled != 1 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestDepositEscrowQuotaExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEscrow = 5
	g := newTestEscrow(t, cfg)
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 10)
	mustDeposit(t, g, "a", 0, 1, 3)
	if _, err := g.Deposit("a", 0, 2, 3); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("quota exceeded: got %v", err)
	}
	id := mustDeposit(t, g, "a", 0, 2, 2)
	if _, err := g.Deposit("a", 0, 3, 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("quota exceeded at the limit: got %v", err)
	}
	if err := g.Cancel(id); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	mustDeposit(t, g, "a", 0, 3, 2)
	stats := g.Stats()
	if stats.EscrowedUnits != 5 || stats.ActiveOffers != 2 || stats.Deposited != 3 || stats.Cancelled != 1 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestDepositRoundFullAndSlotReuse(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	for _, name := range []string{"a", "b", "c"} {
		mustPlayer(t, g, name, 10)
		mustGrant(t, g, name, 10)
	}
	idA := mustDeposit(t, g, "a", 0, 7, 1)
	mustDeposit(t, g, "b", 0, 7, 1)
	if _, err := g.Deposit("c", 0, 7, 1); !errors.Is(err, impl.ErrRoundFull) {
		t.Fatalf("round full: got %v", err)
	}
	mustDeposit(t, g, "c", 0, 8, 1)
	if err := g.Cancel(idA); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	mustDeposit(t, g, "c", 0, 7, 1)
	if err := g.Commit(7); err != nil {
		t.Fatalf("commit reused round: %v", err)
	}
	bInfo := mustPlayerInfo(t, g, "b")
	if bInfo.Held != 10 || bInfo.Escrowed != 0 {
		t.Fatalf("b after commit: %+v", bInfo)
	}
	cInfo := mustPlayerInfo(t, g, "c")
	if cInfo.Held != 9 || cInfo.Escrowed != 1 {
		t.Fatalf("c after commit: %+v", cInfo)
	}
	stats := g.Stats()
	if stats.SettledRounds != 1 || stats.ActiveOffers != 1 || stats.EscrowedUnits != 1 || stats.Rejected != 1 || stats.Cancelled != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestCancelReturnsUnitsExactlyOnce(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 5)
	id := mustDeposit(t, g, "a", 0, 1, 2)
	if err := g.Cancel(id); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	info := mustPlayerInfo(t, g, "a")
	if info.Held != 5 || info.Escrowed != 0 || info.Offers != 0 {
		t.Fatalf("after cancel: %+v", info)
	}
	if offer := mustOfferInfo(t, g, id); offer.State != impl.OfferCancelled {
		t.Fatalf("offer state: %+v", offer)
	}
	if err := g.Cancel(id); !errors.Is(err, impl.ErrOfferClosed) {
		t.Fatalf("double cancel: got %v", err)
	}
	if err := g.Cancel(0); !errors.Is(err, impl.ErrOfferUnknown) {
		t.Fatalf("cancel zero: got %v", err)
	}
	id2 := mustDeposit(t, g, "a", 0, 2, 1)
	if id2 <= id {
		t.Fatalf("ids not increasing: %d then %d", id, id2)
	}
	stats := g.Stats()
	if stats.Cancelled != 1 || stats.Deposited != 2 || stats.ActiveOffers != 1 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestCancelVoidedOfferRejected(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 5)
	id := mustDeposit(t, g, "a", 0, 1, 2)
	if err := g.AdvanceGeneration("a", 1); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if err := g.Cancel(id); !errors.Is(err, impl.ErrOfferClosed) {
		t.Fatalf("cancel voided offer: got %v", err)
	}
	info := mustPlayerInfo(t, g, "a")
	if info.Held != 5 || info.Escrowed != 0 {
		t.Fatalf("double refund: %+v", info)
	}
	stats := g.Stats()
	if stats.VoidedOffers != 1 || stats.Cancelled != 0 || stats.Rejected != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestCommitSettlesRoundTransfersExactly(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustPlayer(t, g, "b", 10)
	mustGrant(t, g, "a", 4)
	mustGrant(t, g, "b", 4)
	idA := mustDeposit(t, g, "a", 0, 1, 3)
	idB := mustDeposit(t, g, "b", 0, 1, 2)
	if err := g.Commit(1); err != nil {
		t.Fatalf("commit: %v", err)
	}
	aInfo := mustPlayerInfo(t, g, "a")
	if aInfo.Held != 3 || aInfo.Escrowed != 0 || aInfo.Free != 7 || aInfo.Offers != 0 {
		t.Fatalf("a after commit: %+v", aInfo)
	}
	bInfo := mustPlayerInfo(t, g, "b")
	if bInfo.Held != 5 || bInfo.Escrowed != 0 || bInfo.Free != 5 {
		t.Fatalf("b after commit: %+v", bInfo)
	}
	if offer := mustOfferInfo(t, g, idA); offer.State != impl.OfferSettled {
		t.Fatalf("offer a state: %+v", offer)
	}
	if offer := mustOfferInfo(t, g, idB); offer.State != impl.OfferSettled {
		t.Fatalf("offer b state: %+v", offer)
	}
	if err := g.Commit(1); !errors.Is(err, impl.ErrRoundIncomplete) {
		t.Fatalf("second commit: got %v", err)
	}
	stats := g.Stats()
	if stats.SettledRounds != 1 || stats.ActiveOffers != 0 || stats.EscrowedUnits != 0 || stats.Deposited != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestCommitRejectsBadAndIncompleteRound(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	if err := g.Commit(0); !errors.Is(err, impl.ErrInvalidRound) {
		t.Fatalf("round zero: got %v", err)
	}
	if err := g.Commit(99); !errors.Is(err, impl.ErrRoundIncomplete) {
		t.Fatalf("empty round: got %v", err)
	}
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 5)
	id := mustDeposit(t, g, "a", 0, 1, 2)
	if err := g.Commit(1); !errors.Is(err, impl.ErrRoundIncomplete) {
		t.Fatalf("single-sided round: got %v", err)
	}
	info := mustPlayerInfo(t, g, "a")
	if info.Held != 3 || info.Escrowed != 2 {
		t.Fatalf("state changed after incomplete commit: %+v", info)
	}
	if offer := mustOfferInfo(t, g, id); offer.State != impl.OfferActive {
		t.Fatalf("offer state: %+v", offer)
	}
	if stats := g.Stats(); stats.SettledRounds != 0 || stats.Rejected != 3 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestCommitRejectsSelfTradeRound(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "s", 10)
	mustGrant(t, g, "s", 5)
	id1 := mustDeposit(t, g, "s", 0, 4, 2)
	id2 := mustDeposit(t, g, "s", 0, 4, 3)
	if err := g.Commit(4); !errors.Is(err, impl.ErrSelfTrade) {
		t.Fatalf("self trade: got %v", err)
	}
	info := mustPlayerInfo(t, g, "s")
	if info.Held != 0 || info.Escrowed != 5 || info.Offers != 2 {
		t.Fatalf("self trade changed state: %+v", info)
	}
	if offer := mustOfferInfo(t, g, id1); offer.State != impl.OfferActive {
		t.Fatalf("offer1 state: %+v", offer)
	}
	if offer := mustOfferInfo(t, g, id2); offer.State != impl.OfferActive {
		t.Fatalf("offer2 state: %+v", offer)
	}
	if stats := g.Stats(); stats.SettledRounds != 0 || stats.Rejected != 1 {
		t.Fatalf("stats: %+v", stats)
	}
	if err := g.Cancel(id1); err != nil {
		t.Fatalf("cancel1: %v", err)
	}
	if err := g.Cancel(id2); err != nil {
		t.Fatalf("cancel2: %v", err)
	}
}

func TestCommitCapacityFailureIsAtomic(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 4)
	mustPlayer(t, g, "b", 10)
	mustGrant(t, g, "a", 3)
	mustGrant(t, g, "b", 10)
	idA := mustDeposit(t, g, "a", 0, 2, 3)
	idB := mustDeposit(t, g, "b", 0, 2, 5)
	if err := g.Commit(2); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("receiver overflow: got %v", err)
	}
	aInfo := mustPlayerInfo(t, g, "a")
	if aInfo.Held != 0 || aInfo.Escrowed != 3 {
		t.Fatalf("a changed: %+v", aInfo)
	}
	bInfo := mustPlayerInfo(t, g, "b")
	if bInfo.Held != 5 || bInfo.Escrowed != 5 {
		t.Fatalf("b changed: %+v", bInfo)
	}
	if offer := mustOfferInfo(t, g, idA); offer.State != impl.OfferActive {
		t.Fatalf("offer a state: %+v", offer)
	}
	if offer := mustOfferInfo(t, g, idB); offer.State != impl.OfferActive {
		t.Fatalf("offer b state: %+v", offer)
	}
	stats := g.Stats()
	if stats.SettledRounds != 0 || stats.ActiveOffers != 2 || stats.EscrowedUnits != 8 || stats.Rejected != 1 {
		t.Fatalf("stats: %+v", stats)
	}
	if err := g.Cancel(idA); err != nil {
		t.Fatalf("cancel a: %v", err)
	}
	if err := g.Cancel(idB); err != nil {
		t.Fatalf("cancel b: %v", err)
	}
}

func TestCommitFencesAfterGenerationAdvance(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustPlayer(t, g, "b", 10)
	mustGrant(t, g, "a", 5)
	mustGrant(t, g, "b", 5)
	mustDeposit(t, g, "a", 0, 5, 2)
	mustDeposit(t, g, "b", 0, 5, 2)
	if err := g.AdvanceGeneration("a", 1); err != nil {
		t.Fatalf("advance a: %v", err)
	}
	if err := g.Commit(5); !errors.Is(err, impl.ErrRoundIncomplete) {
		t.Fatalf("commit with voided side: got %v", err)
	}
	aInfo := mustPlayerInfo(t, g, "a")
	if aInfo.Held != 5 || aInfo.Escrowed != 0 || aInfo.Generation != 1 {
		t.Fatalf("a after advance: %+v", aInfo)
	}
	bInfo := mustPlayerInfo(t, g, "b")
	if bInfo.Held != 3 || bInfo.Escrowed != 2 {
		t.Fatalf("b untouched: %+v", bInfo)
	}
	if err := g.AdvanceGeneration("b", 1); err != nil {
		t.Fatalf("advance b: %v", err)
	}
	if err := g.Commit(5); !errors.Is(err, impl.ErrRoundIncomplete) {
		t.Fatalf("commit with both sides voided: got %v", err)
	}
	if _, err := g.Deposit("a", 0, 5, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale deposit: got %v", err)
	}
	mustDeposit(t, g, "a", 1, 5, 1)
	stats := g.Stats()
	if stats.VoidedOffers != 2 || stats.GenerationHops != 2 || stats.SettledRounds != 0 || stats.Rejected != 3 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestAdvanceGenerationVoidsAllOffers(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 10)
	id1 := mustDeposit(t, g, "a", 0, 1, 2)
	id2 := mustDeposit(t, g, "a", 0, 2, 3)
	id3 := mustDeposit(t, g, "a", 0, 3, 1)
	if err := g.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("advance: %v", err)
	}
	info := mustPlayerInfo(t, g, "a")
	if info.Held != 10 || info.Escrowed != 0 || info.Offers != 0 || info.Generation != 2 {
		t.Fatalf("player after advance: %+v", info)
	}
	for _, id := range []uint64{id1, id2, id3} {
		if offer := mustOfferInfo(t, g, id); offer.State != impl.OfferVoided {
			t.Fatalf("offer %d state: %+v", id, offer)
		}
	}
	for _, round := range []uint64{1, 2, 3} {
		if err := g.Commit(round); !errors.Is(err, impl.ErrRoundIncomplete) {
			t.Fatalf("commit round %d: got %v", round, err)
		}
	}
	stats := g.Stats()
	if stats.VoidedOffers != 3 || stats.GenerationHops != 1 || stats.ActiveOffers != 0 || stats.EscrowedUnits != 0 || stats.Rejected != 3 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestAdvanceGenerationRejectsRegressionAndReuse(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	if err := g.AdvanceGeneration("a", 5); err != nil {
		t.Fatalf("advance to 5: %v", err)
	}
	for _, gen := range []uint64{5, 4, 0} {
		if err := g.AdvanceGeneration("a", gen); !errors.Is(err, impl.ErrGenerationRegression) {
			t.Fatalf("gen=%d: expected ErrGenerationRegression, got %v", gen, err)
		}
	}
	if info := mustPlayerInfo(t, g, "a"); info.Generation != 5 {
		t.Fatalf("generation moved: %+v", info)
	}
	if err := g.AdvanceGeneration("a", 6); err != nil {
		t.Fatalf("advance to 6: %v", err)
	}
	if stats := g.Stats(); stats.GenerationHops != 2 || stats.Rejected != 3 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestAdvanceGenerationUnknownPlayer(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	if err := g.AdvanceGeneration("ghost", 1); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("unknown player: got %v", err)
	}
	if stats := g.Stats(); stats.Players != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after unknown advance: %+v", stats)
	}
	mustPlayer(t, g, "a", 10)
	if err := g.AdvanceGeneration("ghost", 2); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("unknown player again: got %v", err)
	}
	if stats := g.Stats(); stats.Players != 1 || stats.GenerationHops != 0 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestAdvanceGenerationAtMaxGeneration(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 1)
	max := ^uint64(0)
	if err := g.AdvanceGeneration("a", max); err != nil {
		t.Fatalf("advance to max: %v", err)
	}
	mustDeposit(t, g, "a", max, 1, 1)
	if err := g.AdvanceGeneration("a", max); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("reuse max: got %v", err)
	}
	if err := g.AdvanceGeneration("a", max-1); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("regress below max: got %v", err)
	}
	if _, err := g.Deposit("a", max-1, 2, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale below max: got %v", err)
	}
	info := mustPlayerInfo(t, g, "a")
	if info.Generation != max || info.Escrowed != 1 {
		t.Fatalf("player info: %+v", info)
	}
	if stats := g.Stats(); stats.Rejected != 3 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestRestoreRejectsCorruptOrVersionedSnapshot(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 5)
	id := mustDeposit(t, g, "a", 0, 1, 2)
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	raw := decodeRaw(t, good)
	withVersion := func(v float64) []byte {
		clone := make(map[string]interface{}, len(raw))
		for k, val := range raw {
			clone[k] = val
		}
		clone["version"] = v
		return encodeRaw(t, clone)
	}
	bad := [][]byte{
		nil,
		{},
		[]byte("{"),
		[]byte("null"),
		[]byte(`{"version":1}`),
		withVersion(0),
		withVersion(2),
	}
	for i, data := range bad {
		if err := g.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
	}
	info := mustPlayerInfo(t, g, "a")
	if info.Held != 3 || info.Escrowed != 2 {
		t.Fatalf("state changed: %+v", info)
	}
	if offer := mustOfferInfo(t, g, id); offer.State != impl.OfferActive {
		t.Fatalf("offer changed: %+v", offer)
	}
	if stats := g.Stats(); stats.Deposited != 1 || stats.ActiveOffers != 1 || stats.EscrowedUnits != 2 {
		t.Fatalf("stats changed: %+v", stats)
	}
}

func TestRestoreRejectsPlayerInconsistencyAtomically(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 5)
	id := mustDeposit(t, g, "a", 0, 1, 2)
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	mutations := []func(map[string]interface{}){
		func(raw map[string]interface{}) { playerAt(raw, 0)["held"] = float64(9) },
		func(raw map[string]interface{}) { playerAt(raw, 0)["escrowed"] = float64(1) },
		func(raw map[string]interface{}) { playerAt(raw, 0)["slots"] = float64(1) },
		func(raw map[string]interface{}) { playerAt(raw, 0)["generation"] = float64(5) },
		func(raw map[string]interface{}) { offerAt(raw, 0, 0)["generation"] = float64(7) },
	}
	for i, mutate := range mutations {
		raw := decodeRaw(t, good)
		mutate(raw)
		if err := g.Restore(encodeRaw(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("mutation %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		info := mustPlayerInfo(t, g, "a")
		if info.Held != 3 || info.Escrowed != 2 {
			t.Fatalf("mutation %d changed state: %+v", i, info)
		}
		if offer := mustOfferInfo(t, g, id); offer.State != impl.OfferActive {
			t.Fatalf("mutation %d changed offer: %+v", i, offer)
		}
	}
}

func TestRestoreRejectsOfferLevelInconsistencyAtomically(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustPlayer(t, g, "b", 10)
	mustGrant(t, g, "a", 4)
	mustGrant(t, g, "b", 4)
	idA := mustDeposit(t, g, "a", 0, 1, 2)
	idB := mustDeposit(t, g, "b", 0, 2, 1)
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	mutations := []func(map[string]interface{}){
		func(raw map[string]interface{}) { offerAt(raw, 0, 0)["id"] = float64(0) },
		func(raw map[string]interface{}) { offerAt(raw, 0, 0)["units"] = float64(0) },
		func(raw map[string]interface{}) { offerAt(raw, 0, 0)["units"] = float64(1001) },
		func(raw map[string]interface{}) { offerAt(raw, 0, 0)["round"] = float64(0) },
		func(raw map[string]interface{}) {
			clone := offerAt(raw, 0, 0)
			playerAt(raw, 1)["offers"] = append(offersAt(raw, 1), clone)
		},
		func(raw map[string]interface{}) {
			dup := map[string]interface{}{
				"name": "a", "slots": float64(10), "held": float64(0),
				"escrowed": float64(0), "generation": float64(0), "offers": []interface{}{},
			}
			raw["players"] = append(playersAt(raw), dup)
		},
	}
	for i, mutate := range mutations {
		raw := decodeRaw(t, good)
		mutate(raw)
		if err := g.Restore(encodeRaw(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("mutation %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		aInfo := mustPlayerInfo(t, g, "a")
		if aInfo.Held != 2 || aInfo.Escrowed != 2 {
			t.Fatalf("mutation %d changed a: %+v", i, aInfo)
		}
		bInfo := mustPlayerInfo(t, g, "b")
		if bInfo.Held != 3 || bInfo.Escrowed != 1 {
			t.Fatalf("mutation %d changed b: %+v", i, bInfo)
		}
		if offer := mustOfferInfo(t, g, idA); offer.State != impl.OfferActive {
			t.Fatalf("mutation %d changed offer a: %+v", i, offer)
		}
		if offer := mustOfferInfo(t, g, idB); offer.State != impl.OfferActive {
			t.Fatalf("mutation %d changed offer b: %+v", i, offer)
		}
	}
}

func TestRestoreRejectsLimitAndRoundOverflowAtomically(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustGrant(t, g, "a", 5)
	id := mustDeposit(t, g, "a", 0, 1, 2)
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	configAt := func(raw map[string]interface{}) map[string]interface{} {
		return raw["config"].(map[string]interface{})
	}
	mutations := []func(map[string]interface{}){
		func(raw map[string]interface{}) { raw["next_id"] = float64(0) },
		func(raw map[string]interface{}) { raw["next_id"] = float64(1) },
		func(raw map[string]interface{}) { configAt(raw)["MaxOffers"] = float64(0) },
		func(raw map[string]interface{}) { configAt(raw)["MaxUnits"] = float64(0) },
		func(raw map[string]interface{}) { configAt(raw)["MaxPlayers"] = float64(0) },
		func(raw map[string]interface{}) { configAt(raw)["MaxEscrow"] = float64(0) },
		func(raw map[string]interface{}) { configAt(raw)["MaxEscrow"] = float64(1) },
		func(raw map[string]interface{}) {
			player := playerAt(raw, 0)
			player["offers"] = []interface{}{
				map[string]interface{}{"id": float64(10), "generation": float64(0), "round": float64(7), "units": float64(2)},
				map[string]interface{}{"id": float64(11), "generation": float64(0), "round": float64(7), "units": float64(2)},
				map[string]interface{}{"id": float64(12), "generation": float64(0), "round": float64(7), "units": float64(2)},
			}
			player["escrowed"] = float64(6)
			player["held"] = float64(4)
			raw["next_id"] = float64(13)
		},
		func(raw map[string]interface{}) {
			extra := map[string]interface{}{
				"name": "b", "slots": float64(5), "held": float64(0),
				"escrowed": float64(0), "generation": float64(0), "offers": []interface{}{},
			}
			raw["players"] = append(playersAt(raw), extra)
			configAt(raw)["MaxPlayers"] = float64(1)
		},
	}
	for i, mutate := range mutations {
		raw := decodeRaw(t, good)
		mutate(raw)
		if err := g.Restore(encodeRaw(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("mutation %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		info := mustPlayerInfo(t, g, "a")
		if info.Held != 3 || info.Escrowed != 2 {
			t.Fatalf("mutation %d changed state: %+v", i, info)
		}
		if offer := mustOfferInfo(t, g, id); offer.State != impl.OfferActive {
			t.Fatalf("mutation %d changed offer: %+v", i, offer)
		}
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "a", 10)
	mustPlayer(t, g, "b", 10)
	mustGrant(t, g, "a", 6)
	mustGrant(t, g, "b", 6)
	id1 := mustDeposit(t, g, "a", 0, 1, 2)
	id2 := mustDeposit(t, g, "b", 0, 1, 3)
	id3 := mustDeposit(t, g, "a", 0, 2, 1)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	other := newTestEscrow(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	aInfo := mustPlayerInfo(t, other, "a")
	if aInfo.Slots != 10 || aInfo.Held != 3 || aInfo.Escrowed != 3 || aInfo.Free != 4 || aInfo.Offers != 2 || aInfo.Generation != 0 {
		t.Fatalf("restored a: %+v", aInfo)
	}
	bInfo := mustPlayerInfo(t, other, "b")
	if bInfo.Held != 3 || bInfo.Escrowed != 3 || bInfo.Offers != 1 {
		t.Fatalf("restored b: %+v", bInfo)
	}
	if offer := mustOfferInfo(t, other, id1); offer.Round != 1 || offer.Units != 2 || offer.State != impl.OfferActive {
		t.Fatalf("restored offer1: %+v", offer)
	}
	if offer := mustOfferInfo(t, other, id2); offer.Round != 1 || offer.Units != 3 || offer.State != impl.OfferActive {
		t.Fatalf("restored offer2: %+v", offer)
	}
	if offer := mustOfferInfo(t, other, id3); offer.Round != 2 || offer.Units != 1 || offer.State != impl.OfferActive {
		t.Fatalf("restored offer3: %+v", offer)
	}
	stats := other.Stats()
	if stats.Players != 2 || stats.ActiveOffers != 3 || stats.EscrowedUnits != 6 || stats.Granted != 2 || stats.Deposited != 3 {
		t.Fatalf("restored stats: %+v", stats)
	}
	if err := other.Commit(1); err != nil {
		t.Fatalf("commit after restore: %v", err)
	}
	aInfo = mustPlayerInfo(t, other, "a")
	if aInfo.Held != 6 || aInfo.Escrowed != 1 {
		t.Fatalf("a after restored commit: %+v", aInfo)
	}
	bInfo = mustPlayerInfo(t, other, "b")
	if bInfo.Held != 5 || bInfo.Escrowed != 0 {
		t.Fatalf("b after restored commit: %+v", bInfo)
	}
	id4 := mustDeposit(t, other, "a", 0, 9, 2)
	if id4 <= id3 {
		t.Fatalf("next id not preserved: got %d after %d", id4, id3)
	}
	if stats := other.Stats(); stats.ActiveOffers != 2 || stats.EscrowedUnits != 3 || stats.SettledRounds != 1 {
		t.Fatalf("stats after restore use: %+v", stats)
	}
}

func TestConcurrentDeposits64ExactCapacity(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "carrier", 64)
	mustGrant(t, g, "carrier", 64)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		round := uint64(i + 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Deposit("carrier", 0, round, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 64 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 64/0", ok, bad)
	}
	info := mustPlayerInfo(t, g, "carrier")
	if info.Held != 0 || info.Escrowed != 64 || info.Free != 0 || info.Offers != 64 {
		t.Fatalf("player info: %+v", info)
	}
	stats := g.Stats()
	if stats.Deposited != 64 || stats.ActiveOffers != 64 || stats.EscrowedUnits != 64 || stats.Rejected != 0 {
		t.Fatalf("stats: %+v", stats)
	}
	if err := g.Grant("carrier", 1); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity after exact fill: got %v", err)
	}
}

func TestTrapSameRoundDualTarget128SingleWinner(t *testing.T) {
	g := newTestEscrow(t, testConfig())
	mustPlayer(t, g, "aegis", 10)
	mustPlayer(t, g, "bramble", 10)
	mustGrant(t, g, "aegis", 4)
	mustGrant(t, g, "bramble", 4)
	idA := mustDeposit(t, g, "aegis", 0, 9, 3)
	idB := mustDeposit(t, g, "bramble", 0, 9, 2)
	var wins, losses int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := g.Commit(9); err == nil {
				atomic.AddInt64(&wins, 1)
			} else {
				atomic.AddInt64(&losses, 1)
			}
		}()
	}
	wg.Wait()
	if wins != 1 || losses != 127 {
		t.Fatalf("wins=%d losses=%d, want 1/127", wins, losses)
	}
	aInfo := mustPlayerInfo(t, g, "aegis")
	if aInfo.Held != 3 || aInfo.Escrowed != 0 {
		t.Fatalf("aegis after settlement: %+v", aInfo)
	}
	bInfo := mustPlayerInfo(t, g, "bramble")
	if bInfo.Held != 5 || bInfo.Escrowed != 0 {
		t.Fatalf("bramble after settlement: %+v", bInfo)
	}
	if offer := mustOfferInfo(t, g, idA); offer.State != impl.OfferSettled {
		t.Fatalf("offer a state: %+v", offer)
	}
	if offer := mustOfferInfo(t, g, idB); offer.State != impl.OfferSettled {
		t.Fatalf("offer b state: %+v", offer)
	}
	stats := g.Stats()
	if stats.SettledRounds != 1 || stats.ActiveOffers != 0 || stats.EscrowedUnits != 0 {
		t.Fatalf("stats: %+v", stats)
	}
	mustPlayer(t, g, "solo", 10)
	mustGrant(t, g, "solo", 5)
	mustDeposit(t, g, "solo", 0, 10, 2)
	mustDeposit(t, g, "solo", 0, 10, 3)
	if err := g.Commit(10); !errors.Is(err, impl.ErrSelfTrade) {
		t.Fatalf("same-player dual target: got %v", err)
	}
	soloInfo := mustPlayerInfo(t, g, "solo")
	if soloInfo.Held != 0 || soloInfo.Escrowed != 5 || soloInfo.Offers != 2 {
		t.Fatalf("solo after self trade rejection: %+v", soloInfo)
	}
	if stats := g.Stats(); stats.SettledRounds != 1 || stats.ActiveOffers != 2 || stats.EscrowedUnits != 5 {
		t.Fatalf("final stats: %+v", stats)
	}
}
