package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

var (
	// ErrEmptyKey reports a zero-length key. Keys are rejected before any slot
	// is computed.
	ErrEmptyKey = errors.New("empty key")
	// ErrMarkerTooLong reports a hash marker longer than MaxMarkerLength bytes.
	ErrMarkerTooLong = errors.New("hash marker too long")
	// ErrSlotOutOfRange reports a slot that fell outside the fixed slot range.
	ErrSlotOutOfRange = errors.New("slot out of range")
	// ErrMarkerInvalid reports a hash marker that contains ASCII whitespace or
	// control characters and therefore cannot be kept intact while the rest of
	// the key is normalized.
	ErrMarkerInvalid = errors.New("hash marker invalid")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid slotter snapshot")
)

const (
	// SlotCountValue is the fixed number of slots every computed slot falls in.
	SlotCountValue = 16384
	// MaxMarkerLength is the longest hash marker accepted. A marker of exactly
	// this length is still computed; one more byte is rejected.
	MaxMarkerLength = 32
)

const (
	crc16Polynomial = 0x1021
	crc16Initial    = 0x0000
	snapshotVersion = 1
)

var crc16Table = func() [256]uint16 {
	var table [256]uint16
	for i := range table {
		crc := uint16(i) << 8
		for bit := 0; bit < 8; bit++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ crc16Polynomial
			} else {
				crc <<= 1
			}
		}
		table[i] = crc
	}
	return table
}()

// SlotExplain describes one key-to-slot computation so that an audit can check
// the original key, the effective marker, the data that was hashed and the
// resulting slot.
type SlotExplain struct {
	Key       string
	Marker    string
	HasMarker bool
	Data      string
	Slot      uint16
	Reason    string
}

// SlotterStats counts the queries handled by a slotter.
type SlotterStats struct {
	// Queries is the number of KeySlot calls that produced a slot.
	Queries int
	// Marked is the number of successful KeySlot calls that hashed a marker.
	Marked int
	// Unmarked is the number of successful KeySlot calls that hashed data
	// without an effective marker.
	Unmarked int
	// Rejected is the number of KeySlot calls that returned an error.
	Rejected int
}

// RedisHashTagSlotter maps keys to one of 16384 slots by CRC16 over the
// effective hash marker, or over the key itself when no marker applies.
type RedisHashTagSlotter struct {
	mu    sync.RWMutex
	table map[string]uint16
	stats SlotterStats
}

// NewRedisHashTagSlotter creates an empty slotter.
func NewRedisHashTagSlotter() *RedisHashTagSlotter {
	return &RedisHashTagSlotter{table: make(map[string]uint16)}
}

// KeySlot returns the slot of one key.
func (s *RedisHashTagSlotter) KeySlot(key string) (uint16, error) {
	slot, hasMarker, err := s.computeKeySlot(key)

	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.stats.Rejected++
		return 0, err
	}
	s.stats.Queries++
	if hasMarker {
		s.stats.Marked++
	} else {
		s.stats.Unmarked++
	}
	return slot, nil
}

// MarkerOf reports the effective hash marker of a key.
func (s *RedisHashTagSlotter) MarkerOf(key string) (string, bool) {
	if key == "" {
		return "", false
	}
	span, ok := findMarker(key)
	if !ok {
		return "", false
	}
	if err := validateMarker(span.content); err != nil {
		return "", false
	}
	return span.content, true
}

// SlotOfMarker returns the slot of an already extracted marker.
func (s *RedisHashTagSlotter) SlotOfMarker(marker string) (uint16, error) {
	if err := validateMarker(marker); err != nil {
		return 0, err
	}
	return slotForData(marker)
}

// SameSlot reports whether every key maps to the same slot.
func (s *RedisHashTagSlotter) SameSlot(keys ...string) (bool, error) {
	if len(keys) == 0 {
		return true, nil
	}

	first, _, err := s.computeKeySlot(keys[0])
	if err != nil {
		return false, err
	}
	for _, key := range keys[1:] {
		slot, _, err := s.computeKeySlot(key)
		if err != nil {
			return false, err
		}
		if slot != first {
			return false, nil
		}
	}
	return true, nil
}

// CRC16 returns the CRC-16/XMODEM checksum (polynomial 0x1021, initial value
// zero) of data.
func (s *RedisHashTagSlotter) CRC16(data []byte) uint16 {
	return crc16(data)
}

func crc16(data []byte) uint16 {
	crc := uint16(crc16Initial)
	for _, b := range data {
		crc = crc<<8 ^ crc16Table[byte(crc>>8)^b]
	}
	return crc
}

// ValidateKey checks that a key is usable without computing its slot.
func (s *RedisHashTagSlotter) ValidateKey(key string) error {
	if key == "" {
		return ErrEmptyKey
	}
	span, ok := findMarker(key)
	if !ok {
		return nil
	}
	return validateMarker(span.content)
}

// NormalizeKey trims surrounding whitespace and folds the case of the parts
// outside the marker, leaving the marker content untouched.
func (s *RedisHashTagSlotter) NormalizeKey(key string) (string, error) {
	if key == "" {
		return "", ErrEmptyKey
	}

	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return "", ErrEmptyKey
	}

	span, ok := findMarker(trimmed)
	if !ok {
		return strings.ToLower(trimmed), nil
	}
	if err := validateMarker(span.content); err != nil {
		return "", err
	}

	prefix := strings.ToLower(trimmed[:span.open+1])
	suffix := strings.ToLower(trimmed[span.close:])
	return prefix + span.content + suffix, nil
}

// Explain returns the full key-to-slot computation for one key.
func (s *RedisHashTagSlotter) Explain(key string) (SlotExplain, error) {
	explain := SlotExplain{Key: key}
	if key == "" {
		explain.Reason = ErrEmptyKey.Error()
		return explain, ErrEmptyKey
	}

	span, ok := findMarker(key)
	if ok {
		explain.Marker = span.content
		explain.HasMarker = true
		if err := validateMarker(span.content); err != nil {
			explain.Reason = err.Error()
			return explain, err
		}
		explain.Data = span.content
		explain.Reason = fmt.Sprintf("hashed effective marker %q", span.content)
	} else {
		explain.Data = unmarkedData(key)
		explain.Reason = "hashed the whole key"
	}

	slot, err := slotForData(explain.Data)
	if err != nil {
		explain.Slot = 0
		explain.Reason = err.Error()
		return explain, err
	}
	explain.Slot = slot
	return explain, nil
}

// SlotCount returns the fixed number of slots.
func (s *RedisHashTagSlotter) SlotCount() int {
	return SlotCountValue
}

// Snapshot serializes the slotter configuration and statistics.
func (s *RedisHashTagSlotter) Snapshot() ([]byte, error) {
	s.mu.RLock()
	stats := s.stats
	s.mu.RUnlock()

	payload := slotterSnapshot{
		Version:         snapshotVersion,
		SlotCount:       SlotCountValue,
		MaxMarkerLength: MaxMarkerLength,
		CRC16Polynomial: crc16Polynomial,
		CRC16Initial:    crc16Initial,
		Stats:           stats,
	}
	return json.Marshal(payload)
}

// Restore reloads configuration and statistics from a snapshot.
func (s *RedisHashTagSlotter) Restore(data []byte) error {
	var payload slotterSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshot(payload); err != nil {
		return ErrInvalidSnapshot
	}

	s.mu.Lock()
	s.stats = payload.Stats
	s.mu.Unlock()
	return nil
}

// Stats returns the current query counters.
func (s *RedisHashTagSlotter) Stats() SlotterStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stats
}

type markerSpan struct {
	content string
	open    int
	close   int
}

type slotterSnapshot struct {
	Version         int          `json:"version"`
	SlotCount       int          `json:"slot_count"`
	MaxMarkerLength int          `json:"max_marker_length"`
	CRC16Polynomial uint16       `json:"crc16_polynomial"`
	CRC16Initial    uint16       `json:"crc16_initial"`
	Stats           SlotterStats `json:"stats"`
}

func findMarker(key string) (markerSpan, bool) {
	for searchFrom := 0; searchFrom < len(key); {
		relativeOpen := strings.IndexByte(key[searchFrom:], '{')
		if relativeOpen < 0 {
			return markerSpan{}, false
		}
		open := searchFrom + relativeOpen

		relativeClose := strings.IndexByte(key[open+1:], '}')
		if relativeClose < 0 {
			return markerSpan{}, false
		}
		close := open + 1 + relativeClose
		if close > open+1 {
			return markerSpan{
				content: key[open+1 : close],
				open:    open,
				close:   close,
			}, true
		}
		searchFrom = close + 1
	}
	return markerSpan{}, false
}

func validateMarker(marker string) error {
	if len(marker) > MaxMarkerLength {
		return ErrMarkerTooLong
	}
	for i := 0; i < len(marker); i++ {
		if marker[i] <= 0x20 || marker[i] == 0x7f {
			return ErrMarkerInvalid
		}
	}
	return nil
}

func slotForData(data string) (uint16, error) {
	slot := int(crc16([]byte(data)) % SlotCountValue)
	if slot < 0 || slot >= SlotCountValue {
		return 0, ErrSlotOutOfRange
	}
	return uint16(slot), nil
}

func unmarkedData(key string) string {
	if !strings.Contains(key, "{}") {
		return key
	}

	// Empty marker pairs carry no isolation information, so they are not
	// part of the data hashed for an otherwise unmarked key.
	var data strings.Builder
	data.Grow(len(key))
	for i := 0; i < len(key); {
		if i+1 < len(key) && key[i] == '{' && key[i+1] == '}' {
			i += 2
			continue
		}
		data.WriteByte(key[i])
		i++
	}
	return data.String()
}

func (s *RedisHashTagSlotter) computeKeySlot(key string) (uint16, bool, error) {
	if key == "" {
		return 0, false, ErrEmptyKey
	}

	span, ok := findMarker(key)
	if !ok {
		slot, err := slotForData(unmarkedData(key))
		return slot, false, err
	}
	if err := validateMarker(span.content); err != nil {
		return 0, true, err
	}
	slot, err := slotForData(span.content)
	return slot, true, err
}

func validateSnapshot(payload slotterSnapshot) error {
	if payload.Version != snapshotVersion ||
		payload.SlotCount != SlotCountValue ||
		payload.MaxMarkerLength != MaxMarkerLength ||
		payload.CRC16Polynomial != crc16Polynomial ||
		payload.CRC16Initial != crc16Initial {
		return ErrInvalidSnapshot
	}

	stats := payload.Stats
	if stats.Queries < 0 || stats.Marked < 0 || stats.Unmarked < 0 || stats.Rejected < 0 {
		return ErrInvalidSnapshot
	}
	if stats.Marked > stats.Queries || stats.Unmarked > stats.Queries {
		return ErrInvalidSnapshot
	}
	if stats.Marked != stats.Queries-stats.Unmarked {
		return ErrInvalidSnapshot
	}
	return nil
}
