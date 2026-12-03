package task

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-14"
)

func newComposer(t *testing.T, layers int) *impl.TileLayerComposer {
	t.Helper()
	c, err := impl.NewTileLayerComposer(layers)
	if err != nil {
		t.Fatalf("NewTileLayerComposer(%d) failed: %v", layers, err)
	}
	if c == nil {
		t.Fatal("NewTileLayerComposer returned nil without an error")
	}
	return c
}

func mustSetCell(t *testing.T, c *impl.TileLayerComposer, layer, x, y, variant int, opaque bool) {
	t.Helper()
	if err := c.SetCell(layer, x, y, variant, opaque); err != nil {
		t.Fatalf("SetCell(%d, %d, %d, %d, %v) failed: %v", layer, x, y, variant, opaque, err)
	}
}

func composeAt(t *testing.T, c *impl.TileLayerComposer, x, y int) impl.ComposedTile {
	t.Helper()
	tile, err := c.ComposeAt(x, y)
	if err != nil {
		t.Fatalf("ComposeAt(%d, %d) failed: %v", x, y, err)
	}
	return tile
}

func TestNewLayerCountValidation(t *testing.T) {
	for _, layers := range []int{0, -1, -8} {
		c, err := impl.NewTileLayerComposer(layers)
		if !errors.Is(err, impl.ErrLayerOutOfRange) {
			t.Fatalf("NewTileLayerComposer(%d) error = %v, want ErrLayerOutOfRange", layers, err)
		}
		if c != nil {
			t.Fatalf("NewTileLayerComposer(%d) returned a composer together with an error", layers)
		}
	}

	c := newComposer(t, 3)
	stats := c.Stats()
	if stats.Layers != 3 || stats.Cells != 0 {
		t.Fatalf("Stats of a new composer = %+v, want 3 layers and no cells", stats)
	}
	if tile := composeAt(t, c, 0, 0); !tile.Empty || tile.Layer != -1 {
		t.Fatalf("tile of a new composer = %+v, want an empty tile", tile)
	}
}

func TestSetCellLayerBoundaries(t *testing.T) {
	c := newComposer(t, 2)
	for _, layer := range []int{-1, 2} {
		if err := c.SetCell(layer, 0, 0, 1, true); !errors.Is(err, impl.ErrLayerOutOfRange) {
			t.Fatalf("SetCell on layer %d error = %v, want ErrLayerOutOfRange", layer, err)
		}
		if err := c.ClearCell(layer, 0, 0); !errors.Is(err, impl.ErrLayerOutOfRange) {
			t.Fatalf("ClearCell on layer %d error = %v, want ErrLayerOutOfRange", layer, err)
		}
		if _, err := c.LayerMask(layer, 0, 0); !errors.Is(err, impl.ErrLayerOutOfRange) {
			t.Fatalf("LayerMask on layer %d error = %v, want ErrLayerOutOfRange", layer, err)
		}
	}
	if stats := c.Stats(); stats.Cells != 0 {
		t.Fatalf("a rejected layer write changed the cell count: %+v", stats)
	}
}

func TestSetCellCoordinateBoundaries(t *testing.T) {
	c := newComposer(t, 1)
	coords := [][2]int{
		{-1, 0},
		{0, -1},
		{impl.MapWidth, 0},
		{0, impl.MapHeight},
		{impl.MapWidth + 3, 2},
	}
	for _, p := range coords {
		if err := c.SetCell(0, p[0], p[1], 1, true); !errors.Is(err, impl.ErrOutOfBounds) {
			t.Fatalf("SetCell(%d, %d) error = %v, want ErrOutOfBounds", p[0], p[1], err)
		}
		if err := c.ClearCell(0, p[0], p[1]); !errors.Is(err, impl.ErrOutOfBounds) {
			t.Fatalf("ClearCell(%d, %d) error = %v, want ErrOutOfBounds", p[0], p[1], err)
		}
		if _, err := c.LayerMask(0, p[0], p[1]); !errors.Is(err, impl.ErrOutOfBounds) {
			t.Fatalf("LayerMask(%d, %d) error = %v, want ErrOutOfBounds", p[0], p[1], err)
		}
	}
	if _, err := c.ComposeAt(-1, 0); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("ComposeAt(-1, 0) error = %v, want ErrOutOfBounds", err)
	}
	if _, err := c.ComposeAt(0, impl.MapHeight); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("ComposeAt(0, %d) error = %v, want ErrOutOfBounds", impl.MapHeight, err)
	}
	if stats := c.Stats(); stats.Cells != 0 {
		t.Fatalf("a rejected coordinate write changed the cell count: %+v", stats)
	}
}

func TestSetCellVariantValidation(t *testing.T) {
	c := newComposer(t, 1)
	mustSetCell(t, c, 0, 4, 4, 7, true)
	for _, variant := range []int{-1, impl.MaxVariant + 1} {
		if err := c.SetCell(0, 4, 4, variant, true); !errors.Is(err, impl.ErrInvalidCell) {
			t.Fatalf("SetCell with variant %d error = %v, want ErrInvalidCell", variant, err)
		}
	}
	if !c.Visible(0, 4, 4) {
		t.Fatal("a rejected variant removed the stored tile")
	}
	if tile := composeAt(t, c, 4, 4); tile.Empty || tile.Layer != 0 || tile.Variant != 7 {
		t.Fatalf("tile after a rejected variant = %+v, want layer 0 variant 7", tile)
	}
	mustSetCell(t, c, 0, 4, 4, impl.MaxVariant, true)
	if !c.Visible(0, 4, 4) {
		t.Fatal("the highest accepted variant was not stored")
	}
	if stats := c.Stats(); stats.Cells != 1 {
		t.Fatalf("Stats after one overwritten cell = %+v, want one cell", stats)
	}
}

func TestComposeTopmostOpaqueWins(t *testing.T) {
	c := newComposer(t, 3)
	mustSetCell(t, c, 0, 2, 2, 1, true)
	mustSetCell(t, c, 1, 2, 2, 2, false)
	if tile := composeAt(t, c, 2, 2); tile.Empty || tile.Layer != 0 || tile.Variant != 1 {
		t.Fatalf("tile under a transparent cell = %+v, want layer 0 variant 1", tile)
	}

	mustSetCell(t, c, 2, 2, 2, 3, true)
	want := impl.ComposedTile{Layer: 2, Variant: 3}
	for round := 0; round < 3; round++ {
		if tile := composeAt(t, c, 2, 2); tile != want {
			t.Fatalf("round %d tile = %+v, want %+v from the topmost opaque cell", round, tile, want)
		}
	}

	mustSetCell(t, c, 2, 2, 2, 4, false)
	if tile := composeAt(t, c, 2, 2); tile != (impl.ComposedTile{Layer: 0, Variant: 1}) {
		t.Fatalf("tile after the top cell turned transparent = %+v, want layer 0 variant 1", tile)
	}
}

func TestComposeEmptyAndTransparentCoordinates(t *testing.T) {
	c := newComposer(t, 2)
	tile := composeAt(t, c, 0, 0)
	if !tile.Empty || tile.Layer != -1 || tile.Variant != 0 {
		t.Fatalf("tile of an empty coordinate = %+v, want an empty tile", tile)
	}

	mustSetCell(t, c, 0, 1, 1, 5, false)
	mustSetCell(t, c, 1, 1, 1, 6, false)
	if tile := composeAt(t, c, 1, 1); !tile.Empty {
		t.Fatalf("tile of an all-transparent coordinate = %+v, want an empty tile", tile)
	}

	rows, err := c.ComposeRect(0, 0, 2, 2)
	if err != nil {
		t.Fatalf("ComposeRect failed: %v", err)
	}
	if len(rows) != 2 || len(rows[0]) != 2 || len(rows[1]) != 2 {
		t.Fatalf("ComposeRect returned %d rows, want a 2x2 block", len(rows))
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			if !rows[y][x].Empty {
				t.Fatalf("cell (%d, %d) = %+v, want an empty tile", x, y, rows[y][x])
			}
		}
	}
}

func TestLayerMaskCountsSameLayerOnly(t *testing.T) {
	c := newComposer(t, 2)
	mustSetCell(t, c, 0, 10, 9, 1, true)
	mustSetCell(t, c, 0, 11, 10, 1, true)
	mustSetCell(t, c, 1, 10, 9, 2, true)
	mustSetCell(t, c, 1, 10, 11, 2, true)

	mask, err := c.LayerMask(0, 10, 10)
	if err != nil {
		t.Fatalf("LayerMask(0, 10, 10) failed: %v", err)
	}
	if want := impl.MaskNorth | impl.MaskEast; mask != want {
		t.Fatalf("layer 0 mask = %#b, want %#b", mask, want)
	}

	mask, err = c.LayerMask(1, 10, 10)
	if err != nil {
		t.Fatalf("LayerMask(1, 10, 10) failed: %v", err)
	}
	if want := impl.MaskNorth | impl.MaskSouth; mask != want {
		t.Fatalf("layer 1 mask = %#b, want %#b", mask, want)
	}

	if _, err := c.LayerMask(2, 10, 10); !errors.Is(err, impl.ErrLayerOutOfRange) {
		t.Fatalf("LayerMask on layer 2 error = %v, want ErrLayerOutOfRange", err)
	}
}

func TestLayerMaskBitLayout(t *testing.T) {
	cases := []struct {
		dx, dy int
		bit    uint8
	}{
		{0, -1, impl.MaskNorth},
		{1, -1, impl.MaskNorthEast},
		{1, 0, impl.MaskEast},
		{1, 1, impl.MaskSouthEast},
		{0, 1, impl.MaskSouth},
		{-1, 1, impl.MaskSouthWest},
		{-1, 0, impl.MaskWest},
		{-1, -1, impl.MaskNorthWest},
	}

	c := newComposer(t, 1)
	for _, tc := range cases {
		mustSetCell(t, c, 0, 12+tc.dx, 12+tc.dy, 1, true)
	}
	mask, err := c.LayerMask(0, 12, 12)
	if err != nil {
		t.Fatalf("LayerMask with every neighbour set failed: %v", err)
	}
	if mask != 0xFF {
		t.Fatalf("full neighbour mask = %#b, want 0xff", mask)
	}

	for _, tc := range cases {
		if err := c.ClearCell(0, 12+tc.dx, 12+tc.dy); err != nil {
			t.Fatalf("ClearCell(%d, %d) failed: %v", 12+tc.dx, 12+tc.dy, err)
		}
	}
	mask, err = c.LayerMask(0, 12, 12)
	if err != nil {
		t.Fatalf("LayerMask with no neighbour set failed: %v", err)
	}
	if mask != 0 {
		t.Fatalf("empty neighbour mask = %#b, want 0", mask)
	}

	for _, tc := range cases {
		mustSetCell(t, c, 0, 12+tc.dx, 12+tc.dy, 1, true)
		mask, err = c.LayerMask(0, 12, 12)
		if err != nil {
			t.Fatalf("LayerMask with one neighbour set failed: %v", err)
		}
		if mask != tc.bit {
			t.Fatalf("mask with only offset (%d, %d) set = %#b, want %#b", tc.dx, tc.dy, mask, tc.bit)
		}
		if err := c.ClearCell(0, 12+tc.dx, 12+tc.dy); err != nil {
			t.Fatalf("ClearCell(%d, %d) failed: %v", 12+tc.dx, 12+tc.dy, err)
		}
	}
}

func TestClearCellRestoresCompositionAndMask(t *testing.T) {
	c := newComposer(t, 2)
	mustSetCell(t, c, 0, 3, 3, 1, true)
	mustSetCell(t, c, 0, 4, 3, 1, true)
	mustSetCell(t, c, 1, 3, 3, 2, true)

	if tile := composeAt(t, c, 3, 3); tile.Layer != 1 || tile.Variant != 2 {
		t.Fatalf("tile before ClearCell = %+v, want layer 1 variant 2", tile)
	}
	if !c.Visible(1, 3, 3) {
		t.Fatal("Visible(1, 3, 3) = false after SetCell")
	}
	if !c.Visible(0, 3, 3) {
		t.Fatal("the covered lower tile is no longer held by its layer")
	}
	mask, err := c.LayerMask(0, 3, 3)
	if err != nil {
		t.Fatalf("LayerMask(0, 3, 3) failed: %v", err)
	}
	if mask != impl.MaskEast {
		t.Fatalf("layer 0 mask before ClearCell = %#b, want %#b", mask, impl.MaskEast)
	}

	if err := c.ClearCell(1, 3, 3); err != nil {
		t.Fatalf("ClearCell(1, 3, 3) failed: %v", err)
	}
	if tile := composeAt(t, c, 3, 3); tile.Layer != 0 || tile.Variant != 1 {
		t.Fatalf("tile after ClearCell = %+v, want layer 0 variant 1", tile)
	}
	if c.Visible(1, 3, 3) {
		t.Fatal("Visible(1, 3, 3) = true after ClearCell")
	}

	if err := c.ClearCell(0, 4, 3); err != nil {
		t.Fatalf("ClearCell(0, 4, 3) failed: %v", err)
	}
	mask, err = c.LayerMask(0, 3, 3)
	if err != nil {
		t.Fatalf("LayerMask after clearing the neighbour failed: %v", err)
	}
	if mask != 0 {
		t.Fatalf("mask after clearing the neighbour = %#b, want 0", mask)
	}

	if err := c.ClearCell(0, 3, 3); err != nil {
		t.Fatalf("ClearCell(0, 3, 3) failed: %v", err)
	}
	if tile := composeAt(t, c, 3, 3); !tile.Empty {
		t.Fatalf("tile after clearing the last cell = %+v, want an empty tile", tile)
	}
	if err := c.ClearCell(0, 3, 3); err != nil {
		t.Fatalf("clearing an empty cell failed: %v", err)
	}
	if stats := c.Stats(); stats.Cells != 0 {
		t.Fatalf("Stats after clearing every cell = %+v, want no cells", stats)
	}
}

func TestComposeRectHalfOpenRanges(t *testing.T) {
	c := newComposer(t, 2)
	mustSetCell(t, c, 0, 0, 0, 1, true)
	mustSetCell(t, c, 0, 1, 1, 3, true)
	mustSetCell(t, c, 1, impl.MapWidth-1, impl.MapHeight-1, 2, true)

	rows, err := c.ComposeRect(0, 0, impl.MapWidth, impl.MapHeight)
	if err != nil {
		t.Fatalf("ComposeRect over the whole map failed: %v", err)
	}
	if len(rows) != impl.MapHeight {
		t.Fatalf("ComposeRect returned %d rows, want %d", len(rows), impl.MapHeight)
	}
	for y := 0; y < impl.MapHeight; y++ {
		if len(rows[y]) != impl.MapWidth {
			t.Fatalf("row %d width = %d, want %d", y, len(rows[y]), impl.MapWidth)
		}
	}
	if rows[0][0] != (impl.ComposedTile{Layer: 0, Variant: 1}) {
		t.Fatalf("cell (0, 0) = %+v, want layer 0 variant 1", rows[0][0])
	}
	if !rows[0][1].Empty {
		t.Fatalf("cell (1, 0) = %+v, want an empty tile", rows[0][1])
	}
	last := rows[impl.MapHeight-1][impl.MapWidth-1]
	if last != (impl.ComposedTile{Layer: 1, Variant: 2}) {
		t.Fatalf("last column cell = %+v, want layer 1 variant 2", last)
	}

	small, err := c.ComposeRect(1, 1, 2, 2)
	if err != nil {
		t.Fatalf("ComposeRect over a single cell failed: %v", err)
	}
	if len(small) != 1 || len(small[0]) != 1 || small[0][0] != (impl.ComposedTile{Layer: 0, Variant: 3}) {
		t.Fatalf("ComposeRect(1, 1, 2, 2) = %+v, want layer 0 variant 3", small)
	}

	badRects := [][4]int{
		{-1, 0, 2, 2},
		{0, 0, impl.MapWidth + 1, 2},
		{2, 0, 1, 2},
		{0, 0, 2, -1},
		{0, 0, impl.MapWidth, impl.MapHeight + 1},
	}
	for _, r := range badRects {
		if _, err := c.ComposeRect(r[0], r[1], r[2], r[3]); !errors.Is(err, impl.ErrOutOfBounds) {
			t.Fatalf("ComposeRect%v error = %v, want ErrOutOfBounds", r, err)
		}
	}

	empty, err := c.ComposeRect(3, 3, 3, 9)
	if err != nil {
		t.Fatalf("ComposeRect over a zero-width rectangle failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("a zero-width ComposeRect returned %d rows, want none", len(empty))
	}
}

func TestRecomputeRectCountsCells(t *testing.T) {
	c := newComposer(t, 2)
	mustSetCell(t, c, 0, 2, 2, 1, true)
	mustSetCell(t, c, 0, 3, 3, 2, false)
	before := c.Stats()

	count, err := c.RecomputeRect(2, 2, 5, 4)
	if err != nil {
		t.Fatalf("RecomputeRect(2, 2, 5, 4) failed: %v", err)
	}
	if count != 6 {
		t.Fatalf("RecomputeRect(2, 2, 5, 4) = %d, want 6", count)
	}
	after := c.Stats()
	if after.RecomputedCells != before.RecomputedCells+6 {
		t.Fatalf("recomputed cells = %d, want %d", after.RecomputedCells, before.RecomputedCells+6)
	}
	if tile := composeAt(t, c, 2, 2); tile.Layer != 0 || tile.Variant != 1 {
		t.Fatalf("tile after RecomputeRect = %+v, want layer 0 variant 1", tile)
	}

	if zero, err := c.RecomputeRect(2, 2, 2, 2); err != nil || zero != 0 {
		t.Fatalf("RecomputeRect over an empty rectangle = (%d, %v), want (0, nil)", zero, err)
	}
	if _, err := c.RecomputeRect(0, 0, impl.MapWidth+1, 1); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("RecomputeRect beyond the map error = %v, want ErrOutOfBounds", err)
	}
	if got := c.Stats().RecomputedCells; got != after.RecomputedCells {
		t.Fatalf("a rejected RecomputeRect changed the counter: %d -> %d", after.RecomputedCells, got)
	}
}

func TestMoveLayerReordersStacking(t *testing.T) {
	c := newComposer(t, 3)
	mustSetCell(t, c, 0, 5, 5, 1, true)
	mustSetCell(t, c, 1, 5, 5, 2, true)

	if tile := composeAt(t, c, 5, 5); tile.Layer != 1 || tile.Variant != 2 {
		t.Fatalf("tile before any move = %+v, want layer 1 variant 2", tile)
	}
	if err := c.MoveLayer(1, 0); err != nil {
		t.Fatalf("MoveLayer(1, 0) failed: %v", err)
	}
	if tile := composeAt(t, c, 5, 5); tile.Layer != 0 || tile.Variant != 1 {
		t.Fatalf("tile after MoveLayer(1, 0) = %+v, want layer 0 variant 1", tile)
	}
	if err := c.MoveLayer(1, 2); err != nil {
		t.Fatalf("MoveLayer(1, 2) failed: %v", err)
	}
	if tile := composeAt(t, c, 5, 5); tile.Layer != 1 || tile.Variant != 2 {
		t.Fatalf("tile after MoveLayer(1, 2) = %+v, want layer 1 variant 2", tile)
	}

	for _, move := range [][2]int{{2, 2}, {-1, 0}, {0, 3}} {
		if err := c.MoveLayer(move[0], move[1]); !errors.Is(err, impl.ErrLayerOrderConflict) {
			t.Fatalf("MoveLayer(%d, %d) error = %v, want ErrLayerOrderConflict", move[0], move[1], err)
		}
	}
	if tile := composeAt(t, c, 5, 5); tile.Layer != 1 || tile.Variant != 2 {
		t.Fatalf("a rejected move changed the composition: %+v", tile)
	}
	if stats := c.Stats(); stats.LayerMoves != 2 {
		t.Fatalf("LayerMoves = %d, want 2", stats.LayerMoves)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newComposer(t, 3)
	mustSetCell(t, c, 0, 1, 1, 1, true)
	mustSetCell(t, c, 1, 1, 1, 2, false)
	mustSetCell(t, c, 2, 1, 1, 3, true)
	mustSetCell(t, c, 2, impl.MapWidth-1, impl.MapHeight-1, 4, true)
	if err := c.MoveLayer(2, 0); err != nil {
		t.Fatalf("MoveLayer(2, 0) failed: %v", err)
	}

	before, err := c.ComposeRect(0, 0, impl.MapWidth, impl.MapHeight)
	if err != nil {
		t.Fatalf("ComposeRect before Snapshot failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 || !json.Valid(data) {
		t.Fatalf("Snapshot payload is not valid JSON: %q", data)
	}

	restored, err := impl.NewTileLayerComposer(1)
	if err != nil {
		t.Fatalf("NewTileLayerComposer(1) failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Layers != 3 {
		t.Fatalf("restored layer count = %d, want 3", stats.Layers)
	}
	after, err := restored.ComposeRect(0, 0, impl.MapWidth, impl.MapHeight)
	if err != nil {
		t.Fatalf("ComposeRect after Restore failed: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("restored map has %d rows, want %d", len(after), len(before))
	}
	for y := 0; y < len(before); y++ {
		if len(after[y]) != len(before[y]) {
			t.Fatalf("restored row %d has %d cells, want %d", y, len(after[y]), len(before[y]))
		}
		for x := 0; x < len(before[y]); x++ {
			if after[y][x] != before[y][x] {
				t.Fatalf("cell (%d, %d) after Restore = %+v, want %+v", x, y, after[y][x], before[y][x])
			}
		}
	}
	if !restored.Visible(2, impl.MapWidth-1, impl.MapHeight-1) {
		t.Fatal("the restored composer lost the top right tile")
	}

	badPayloads := [][]byte{
		[]byte("{not-json"),
		[]byte(`{"version":0}`),
		[]byte(`{"version":1,"layers":2,"order":[0]}`),
		[]byte(`{"version":1,"layers":2,"order":[0,0]}`),
		[]byte(`{"version":1,"layers":1,"order":[0],"cells":[{"layer":0,"x":999,"y":0,"variant":1}]}`),
	}
	for _, payload := range badPayloads {
		if err := restored.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", payload, err)
		}
	}
	again, err := restored.ComposeRect(0, 0, impl.MapWidth, impl.MapHeight)
	if err != nil {
		t.Fatalf("ComposeRect after rejected restores failed: %v", err)
	}
	for y := 0; y < len(after); y++ {
		for x := 0; x < len(after[y]); x++ {
			if again[y][x] != after[y][x] {
				t.Fatalf("a rejected Restore changed cell (%d, %d): %+v -> %+v", x, y, after[y][x], again[y][x])
			}
		}
	}
}

func TestConcurrentWritesAndMaskReads(t *testing.T) {
	c := newComposer(t, 1)
	const cx, cy = 9, 9
	dirs := []struct {
		dx, dy int
		bit    uint8
	}{
		{0, -1, impl.MaskNorth},
		{1, -1, impl.MaskNorthEast},
		{1, 0, impl.MaskEast},
		{1, 1, impl.MaskSouthEast},
		{0, 1, impl.MaskSouth},
		{-1, 1, impl.MaskSouthWest},
		{-1, 0, impl.MaskWest},
		{-1, -1, impl.MaskNorthWest},
	}

	const readers = 6
	const loops = 150
	start := make(chan struct{})
	failures := make(chan error, readers+len(dirs))

	var readersWG sync.WaitGroup
	for r := 0; r < readers; r++ {
		readersWG.Add(1)
		go func() {
			defer readersWG.Done()
			<-start
			var last uint8
			for i := 0; i < loops; i++ {
				mask, err := c.LayerMask(0, cx, cy)
				if err != nil {
					failures <- err
					return
				}
				if last&^mask != 0 {
					failures <- errors.New("an observed neighbour bit disappeared again")
					return
				}
				last = mask
			}
		}()
	}

	var writersWG sync.WaitGroup
	for i, d := range dirs {
		writersWG.Add(1)
		go func(variant, dx, dy int) {
			defer writersWG.Done()
			<-start
			if err := c.SetCell(0, cx+dx, cy+dy, variant, true); err != nil {
				failures <- err
			}
		}(i+1, d.dx, d.dy)
	}

	close(start)
	writersWG.Wait()
	readersWG.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("a concurrent call failed: %v", err)
	}

	mask, err := c.LayerMask(0, cx, cy)
	if err != nil {
		t.Fatalf("final LayerMask failed: %v", err)
	}
	if mask != 0xFF {
		t.Fatalf("final neighbour mask = %#b, want 0xff", mask)
	}
	for _, d := range dirs {
		if !c.Visible(0, cx+d.dx, cy+d.dy) {
			t.Fatalf("neighbour offset (%d, %d) is not held after the concurrent writes", d.dx, d.dy)
		}
	}
}

func TestStatsSummarizeState(t *testing.T) {
	c := newComposer(t, 2)
	stats := c.Stats()
	if stats.Layers != 2 || stats.Cells != 0 || stats.MaskQueries != 0 || stats.ComposeQueries != 0 {
		t.Fatalf("Stats of a new composer = %+v, want zero counters", stats)
	}

	mustSetCell(t, c, 0, 1, 1, 1, true)
	mustSetCell(t, c, 1, 2, 2, 2, true)
	if _, err := c.ComposeAt(1, 1); err != nil {
		t.Fatalf("ComposeAt failed: %v", err)
	}
	if _, err := c.ComposeRect(0, 0, 2, 2); err != nil {
		t.Fatalf("ComposeRect failed: %v", err)
	}
	if _, err := c.LayerMask(0, 1, 1); err != nil {
		t.Fatalf("LayerMask failed: %v", err)
	}
	if _, err := c.RecomputeRect(0, 0, 2, 2); err != nil {
		t.Fatalf("RecomputeRect failed: %v", err)
	}

	got := c.Stats()
	if got.Cells != 2 {
		t.Fatalf("Cells = %d, want 2", got.Cells)
	}
	if got.ComposeQueries != 2 {
		t.Fatalf("ComposeQueries = %d, want 2", got.ComposeQueries)
	}
	if got.MaskQueries != 1 {
		t.Fatalf("MaskQueries = %d, want 1", got.MaskQueries)
	}
	if got.RecomputedCells != 4 {
		t.Fatalf("RecomputedCells = %d, want 4", got.RecomputedCells)
	}

	mustSetCell(t, c, 0, 1, 1, 5, true)
	if stats := c.Stats(); stats.Cells != 2 {
		t.Fatalf("overwriting a cell changed Cells to %d, want 2", stats.Cells)
	}
	if err := c.ClearCell(0, 1, 1); err != nil {
		t.Fatalf("ClearCell failed: %v", err)
	}
	if stats := c.Stats(); stats.Cells != 1 {
		t.Fatalf("Cells after one ClearCell = %d, want 1", stats.Cells)
	}
}
