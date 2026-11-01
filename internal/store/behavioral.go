package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// ErrUnknownBehavioralMode is returned when a write uses a mode other than
// shadow, enforce, disabled, or empty.
var ErrUnknownBehavioralMode = errors.New("unknown behavioral mode")

// ErrInvalidBehavioralOverride is returned when a numeric override is present
// and is not a positive integer, or when cooldown_s is not four positive integers.
var ErrInvalidBehavioralOverride = errors.New("invalid behavioral override")

// hostPolicySelectColumns is the SELECT list for every host_policies read.
// NULL behavioral_mode is scanned as shadow. NULL numbers stay unset.
const hostPolicySelectColumns = `id, host, killswitch_required, gatekeeper_required, notes, created_at, updated_at, managed, managed_pack, managed_key, managed_version, managed_name, managed_description, managed_at, behavioral_mode, capacity, leak_num, leak_den, distinct_path_retention_s, cooldown_s, yellow_pair_window_s, yellow_quiet_s`

type policyScanner interface {
	Scan(dest ...any) error
}

func scanHostPolicy(scanner policyScanner) (*HostPolicy, error) {
	var policy HostPolicy
	var notes sql.NullString
	var managed sql.NullInt64
	var managedPack, managedKey, managedName, managedDescription, managedAt sql.NullString
	var managedVersion sql.NullInt64
	var behavioralMode, cooldown sql.NullString
	var capacity, leakNum, leakDen, retention, yellowPair, yellowQuiet sql.NullInt64

	err := scanner.Scan(
		&policy.ID,
		&policy.Host,
		&policy.KillswitchRequired,
		&policy.GatekeeperRequired,
		&notes,
		&policy.CreatedAt,
		&policy.UpdatedAt,
		&managed,
		&managedPack,
		&managedKey,
		&managedVersion,
		&managedName,
		&managedDescription,
		&managedAt,
		&behavioralMode,
		&capacity,
		&leakNum,
		&leakDen,
		&retention,
		&cooldown,
		&yellowPair,
		&yellowQuiet,
	)
	if err != nil {
		return nil, err
	}

	if notes.Valid {
		policy.Notes = &notes.String
	}
	policy.Managed = managed.Valid && managed.Int64 == 1
	if managedPack.Valid {
		policy.ManagedPack = &managedPack.String
	}
	if managedKey.Valid {
		policy.ManagedKey = &managedKey.String
	}
	if managedVersion.Valid {
		v := int(managedVersion.Int64)
		policy.ManagedVersion = &v
	}
	if managedName.Valid {
		policy.ManagedName = &managedName.String
	}
	if managedDescription.Valid {
		policy.ManagedDescription = &managedDescription.String
	}
	if managedAt.Valid {
		policy.ManagedAt = &managedAt.String
	}

	if behavioralMode.Valid && behavioralMode.String != "" {
		policy.BehavioralMode = behavioralMode.String
	} else {
		policy.BehavioralMode = "shadow"
	}
	policy.Capacity = intPtrFromNull(capacity)
	policy.LeakNum = intPtrFromNull(leakNum)
	policy.LeakDen = intPtrFromNull(leakDen)
	policy.DistinctPathRetentionS = intPtrFromNull(retention)
	policy.YellowPairWindowS = intPtrFromNull(yellowPair)
	policy.YellowQuietS = intPtrFromNull(yellowQuiet)
	if cooldown.Valid {
		var parsed [4]int
		if err := json.Unmarshal([]byte(cooldown.String), &parsed); err != nil {
			return nil, fmt.Errorf("invalid cooldown_s: %w", err)
		}
		policy.CooldownS = &parsed
	}

	return &policy, nil
}

func intPtrFromNull(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
}

// CopyBehavioralFields copies mode and overrides from src onto dst.
// Numeric pointers are cloned so the two rows do not share memory.
func CopyBehavioralFields(dst, src *HostPolicy) {
	if dst == nil || src == nil {
		return
	}
	dst.BehavioralMode = src.BehavioralMode
	dst.Capacity = cloneInt(src.Capacity)
	dst.LeakNum = cloneInt(src.LeakNum)
	dst.LeakDen = cloneInt(src.LeakDen)
	dst.DistinctPathRetentionS = cloneInt(src.DistinctPathRetentionS)
	dst.YellowPairWindowS = cloneInt(src.YellowPairWindowS)
	dst.YellowQuietS = cloneInt(src.YellowQuietS)
	if src.CooldownS == nil {
		dst.CooldownS = nil
		return
	}
	copied := *src.CooldownS
	dst.CooldownS = &copied
}

func cloneInt(v *int) *int {
	if v == nil {
		return nil
	}
	n := *v
	return &n
}

type behavioralWrite struct {
	mode        sql.NullString
	capacity    sql.NullInt64
	leakNum     sql.NullInt64
	leakDen     sql.NullInt64
	retention   sql.NullInt64
	cooldown    sql.NullString
	yellowPair  sql.NullInt64
	yellowQuiet sql.NullInt64
}

func behavioralArgs(policy *HostPolicy) (behavioralWrite, error) {
	var out behavioralWrite
	if policy == nil {
		return out, fmt.Errorf("policy is nil")
	}
	mode, err := modeForStorage(policy.BehavioralMode)
	if err != nil {
		return out, err
	}
	capacity, err := positiveOverride("capacity", policy.Capacity)
	if err != nil {
		return out, err
	}
	leakNum, err := positiveOverride("leak_num", policy.LeakNum)
	if err != nil {
		return out, err
	}
	leakDen, err := positiveOverride("leak_den", policy.LeakDen)
	if err != nil {
		return out, err
	}
	retention, err := positiveOverride("distinct_path_retention_s", policy.DistinctPathRetentionS)
	if err != nil {
		return out, err
	}
	yellowPair, err := positiveOverride("yellow_pair_window_s", policy.YellowPairWindowS)
	if err != nil {
		return out, err
	}
	yellowQuiet, err := positiveOverride("yellow_quiet_s", policy.YellowQuietS)
	if err != nil {
		return out, err
	}
	cooldown, err := cooldownForStorage(policy.CooldownS)
	if err != nil {
		return out, err
	}
	out.mode = mode
	out.capacity = capacity
	out.leakNum = leakNum
	out.leakDen = leakDen
	out.retention = retention
	out.cooldown = cooldown
	out.yellowPair = yellowPair
	out.yellowQuiet = yellowQuiet
	return out, nil
}

func modeForStorage(mode string) (sql.NullString, error) {
	switch mode {
	case "":
		return sql.NullString{}, nil
	case "shadow", "enforce", "disabled":
		return sql.NullString{String: mode, Valid: true}, nil
	default:
		return sql.NullString{}, fmt.Errorf("%w: %q", ErrUnknownBehavioralMode, mode)
	}
}

func positiveOverride(name string, v *int) (sql.NullInt64, error) {
	if v == nil {
		return sql.NullInt64{}, nil
	}
	if *v <= 0 {
		return sql.NullInt64{}, fmt.Errorf("%w: %s must be a positive integer", ErrInvalidBehavioralOverride, name)
	}
	return sql.NullInt64{Int64: int64(*v), Valid: true}, nil
}

func cooldownForStorage(v *[4]int) (sql.NullString, error) {
	if v == nil {
		return sql.NullString{}, nil
	}
	for i, n := range *v {
		if n <= 0 {
			return sql.NullString{}, fmt.Errorf("%w: cooldown_s[%d] must be a positive integer", ErrInvalidBehavioralOverride, i)
		}
	}
	encoded, err := json.Marshal(*v)
	if err != nil {
		return sql.NullString{}, fmt.Errorf("%w: cooldown_s: %v", ErrInvalidBehavioralOverride, err)
	}
	return sql.NullString{String: string(encoded), Valid: true}, nil
}
