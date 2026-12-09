package task

import "errors"

var (
	ErrInvalidConfig        = errors.New("invalid config")
	ErrInvalidArgument      = errors.New("invalid argument")
	ErrNodeExists           = errors.New("node already exists")
	ErrNodeUnknown          = errors.New("node is unknown")
	ErrNodeBusy             = errors.New("node owns partitions or is frozen")
	ErrNodeFrozen           = errors.New("node is frozen by another rebalance")
	ErrPartitionExists      = errors.New("partition already exists")
	ErrPartitionUnknown     = errors.New("partition is unknown")
	ErrCapacityExceeded     = errors.New("capacity exceeded")
	ErrGenerationRegression = errors.New("generation must increase")
	ErrGenerationStale      = errors.New("generation is stale")
	ErrAlreadyRebalancing   = errors.New("partition is already rebalancing")
	ErrNotRebalancing       = errors.New("partition is not rebalancing")
	ErrNotOwner             = errors.New("node is not the owner or a rebalance endpoint")
	ErrPendingUnconfirmed   = errors.New("dual-write confirmations are pending")
	ErrTokenUnknown         = errors.New("token is unknown")
	ErrTokenMismatch        = errors.New("token belongs to another partition")
	ErrTokenExpired         = errors.New("token has expired")
	ErrTokenRevoked         = errors.New("token was revoked")
	ErrDuplicateAck         = errors.New("side already acknowledged the sequence")
	ErrSeqAlreadyConfirmed  = errors.New("sequence was already confirmed")
	ErrInvalidSnapshot      = errors.New("invalid snapshot")
)

// Partition phases reported by PartitionInfo.
const (
	StateStable    = "stable"
	StateDualWrite = "dual-write"
)

var errNotImplemented = errors.New("not implemented")

// Config controls the hard limits of a Rebalancer.
type Config struct {
	MaxNodes      int
	MaxPartitions int
	MaxTokens     int
	MaxPending    int
	MaxTTL        uint64
}

// Stats is a point-in-time counter and gauge view.
type Stats struct {
	Nodes                int
	Partitions           int
	StablePartitions     int
	DualWritePartitions  int
	ActiveTokens         int
	PendingAcks          int
	TokensIssued         uint64
	TokensExpired        uint64
	TokensRevoked        uint64
	Confirmations        uint64
	Rejected             uint64
	RebalancesBegun      uint64
	RebalancesCommitted  uint64
	RebalancesRolledBack uint64
}

// NodeInfo is a read-only view of one node.
type NodeInfo struct {
	Name   string
	Owned  int
	Frozen bool
}

// PartitionInfo is a read-only view of one partition.
type PartitionInfo struct {
	Name              string
	Owner             string
	Generation        uint64
	State             string
	Source            string
	Target            string
	PendingGeneration uint64
	PendingAcks       int
}

// TokenInfo is a read-only view of one ownership token.
type TokenInfo struct {
	ID         uint64
	Partition  string
	Node       string
	Generation uint64
	Deadline   uint64
	Valid      bool
}

// Rebalancer is a concurrent partition-ownership/rebalance state machine.
type Rebalancer struct{}

// NewRebalancer validates cfg and returns an empty Rebalancer.
func NewRebalancer(cfg Config) (*Rebalancer, error) {
	return &Rebalancer{}, nil
}

// AddNode registers a node that can own partitions or act as a rebalance endpoint.
func (r *Rebalancer) AddNode(name string) error {
	return errNotImplemented
}

// RemoveNode deletes a node that owns nothing and is not frozen.
func (r *Rebalancer) RemoveNode(name string) error {
	return errNotImplemented
}

// CreatePartition assigns a brand-new partition to an unfrozen node at generation one.
func (r *Rebalancer) CreatePartition(name, owner string) error {
	return errNotImplemented
}

// IssueToken grants a write token bound to one partition, endpoint and generation.
func (r *Rebalancer) IssueToken(partition, node string, gen uint64, ttl uint64, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// RevokeToken invalidates a token immediately.
func (r *Rebalancer) RevokeToken(id uint64) error {
	return errNotImplemented
}

// ExpireTokens sweeps tokens whose deadline is at or before now and returns the count.
func (r *Rebalancer) ExpireTokens(now uint64) int {
	return 0
}

// BeginRebalance freezes the current owner and the target for one higher generation.
func (r *Rebalancer) BeginRebalance(partition, target string, gen uint64) error {
	return errNotImplemented
}

// ConfirmWrite records one endpoint's acknowledgement of a dual-write sequence.
func (r *Rebalancer) ConfirmWrite(partition string, id uint64, seq uint64, now uint64) error {
	return errNotImplemented
}

// CommitRebalance switches ownership to the target once every dual write is confirmed.
func (r *Rebalancer) CommitRebalance(partition string, gen uint64) error {
	return errNotImplemented
}

// RollbackRebalance abandons a dual-write phase but burns its generation.
func (r *Rebalancer) RollbackRebalance(partition string, gen uint64) error {
	return errNotImplemented
}

// Snapshot serializes live ownership, dual-write and token state deterministically.
func (r *Rebalancer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a whole snapshot into temporary state and swaps atomically.
func (r *Rebalancer) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters and gauges.
func (r *Rebalancer) Stats() Stats {
	return Stats{}
}

// NodeInfo returns a copy of one node's state.
func (r *Rebalancer) NodeInfo(name string) (NodeInfo, error) {
	return NodeInfo{}, errNotImplemented
}

// PartitionInfo returns a copy of one partition's state.
func (r *Rebalancer) PartitionInfo(name string) (PartitionInfo, error) {
	return PartitionInfo{}, errNotImplemented
}

// TokenInfo returns a copy of one token's state.
func (r *Rebalancer) TokenInfo(id uint64) (TokenInfo, error) {
	return TokenInfo{}, errNotImplemented
}
