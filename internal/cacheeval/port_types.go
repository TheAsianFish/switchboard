package cacheeval

// PortBuild identifies an embedder build: the exact file, the runtime
// that ran it and how it was called.
type PortBuild struct {
	// Repo, Revision, File, SHA256 and Bytes are the model file's; for an
	// Ollama arm File is the model's name, SHA256 its digest and Bytes its
	// size as Ollama reports them.
	Repo     string `json:"repo,omitempty"`
	Revision string `json:"revision,omitempty"`
	File     string `json:"file"`
	SHA256   string `json:"sha256"`
	Bytes    int64  `json:"bytes"`
	Runtime  string `json:"runtime"`
	Library  string `json:"library,omitempty"`
	Node     string `json:"node,omitempty"`
	Threads  int    `json:"threads,omitempty"`
	// Graph is ONNX Runtime's graph optimisation level, all or disabled.
	Graph string `json:"graph_optimisation,omitempty"`
	// Quantization is what Ollama reports for its file.
	Quantization string `json:"quantization,omitempty"`
	// Batch is the texts per call. MaxTokens is the longest text, special
	// tokens included; it is not known for Ollama.
	Batch     int `json:"batch"`
	MaxTokens int `json:"max_tokens,omitempty"`
}

// PortDiff describes the differences between two runs' cosines of the
// same pairs, first minus second.
type PortDiff struct {
	// Set is a pair set, or AllSets.
	Set   string  `json:"set"`
	Pairs int     `json:"pairs"`
	Mean  float64 `json:"mean"`
	SD    float64 `json:"sd"`
	// AbsP50, AbsP99 and AbsMax are nearest-rank quantiles of the
	// absolute difference.
	AbsP50 float64 `json:"abs_p50"`
	AbsP99 float64 `json:"abs_p99"`
	AbsMax float64 `json:"abs_max"`
}

// AllSets is PortDiff.Set for every pair set together.
const AllSets = "all"

// PortArm is one embedder build's result.
type PortArm struct {
	Name string `json:"name"`
	// Build is nil for the committed Q3 similarities.
	Build *PortBuild `json:"build,omitempty"`
	// Diffs are against the committed Q3 cosines, per set and over all.
	Diffs []PortDiff `json:"diffs,omitempty"`
	// ChangedSide is, per set, how many pairs are hits on one side of the
	// reference threshold here and not in Q3 (or the reverse), before the
	// number guard.
	ChangedSide []int `json:"changed_side,omitempty"`
	// AtReference are the rates, per set, at the reference threshold; Own
	// is the threshold Q3's rule picks on this build. Both with the
	// number guard.
	AtReference []SweepPoint `json:"at_reference"`
	Own         Joint        `json:"own"`
}

// PortCross compares two arms: how far their cosines differ, and what
// each one's threshold gives on the other.
type PortCross struct {
	A     string     `json:"a"`
	B     string     `json:"b"`
	Diffs []PortDiff `json:"diffs"`
	// Near is the same difference over only the pairs, of every set, that B
	// scores at NearFrom or above: where the thresholds lie.
	Near PortDiff `json:"near"`
	// AAtB are arm A's rates per set at B's own threshold, and BAtA the
	// reverse; empty if that threshold was not found.
	AAtB []SweepPoint `json:"a_at_b,omitempty"`
	BAtA []SweepPoint `json:"b_at_a,omitempty"`
	// Both, OnlyA and OnlyB count the first set's positives served by
	// each arm at its own threshold.
	Both  int `json:"both"`
	OnlyA int `json:"only_a"`
	OnlyB int `json:"only_b"`
}

// PortShowcase is the export the browser page uses, and why.
type PortShowcase struct {
	Arm       string  `json:"arm"`
	Threshold float64 `json:"threshold"`
	// Qualifies is false when only fp32 kept its own hit rate and the
	// page takes int8 anyway for its size.
	Qualifies bool   `json:"qualifies"`
	Rule      string `json:"rule"`
}

// PortSummary is the result of `switchboard eval cache-port`.
type PortSummary struct {
	RunInfo
	Target float64 `json:"target"`
	// FineFrom is where this sweep's FineStep begins; Q3's begins at 0.99.
	Step     float64 `json:"step"`
	FineFrom float64 `json:"fine_from"`
	FineStep float64 `json:"fine_step"`
	// Reference is the committed Q3 run the arms are compared with, and
	// ReferenceThreshold the threshold Q3's rule picked on it.
	ReferenceModel     string       `json:"reference_model"`
	ReferenceCommit    string       `json:"reference_commit"`
	ReferenceDate      string       `json:"reference_date"`
	ReferenceThreshold float64      `json:"reference_threshold"`
	NearFrom           float64      `json:"near_from"`
	Sets               []string     `json:"sets"`
	Arms               []PortArm    `json:"arms"`
	Crosses            []PortCross  `json:"crosses"`
	Showcase           PortShowcase `json:"showcase"`
}

// PortVectors holds the vectors one arm computed for a fixed selection of
// pairs, so a page can score them without downloading the model.
type PortVectors struct {
	RunInfo
	Arm   string           `json:"arm"`
	Build *PortBuild       `json:"build"`
	Rule  string           `json:"rule"`
	Pairs []PortVectorPair `json:"pairs"`
}

// PortVectorPair is one selected pair. The vectors are base64 of
// little-endian float32.
type PortVectorPair struct {
	Set string `json:"set"`
	Pair
	Cos     float64 `json:"cos"`
	VectorA string  `json:"vector_a"`
	VectorB string  `json:"vector_b"`
}
