package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// HostPolicy represents a host policy in the database
type HostPolicy struct {
	ID                 int64   `json:"id"`
	Host               string  `json:"host"`
	KillswitchRequired bool    `json:"killswitch_required"`
	GatekeeperRequired bool    `json:"gatekeeper_required"`
	Notes              *string `json:"notes,omitempty"`
	CreatedAt          string  `json:"created_at"`
	UpdatedAt          string  `json:"updated_at"`
	Managed            bool    `json:"managed"`
	ManagedPack        *string `json:"managed_pack,omitempty"`
	ManagedKey         *string `json:"managed_key,omitempty"`
	ManagedVersion     *int    `json:"managed_version,omitempty"`
	ManagedName        *string `json:"managed_name,omitempty"`
	ManagedDescription *string `json:"managed_description,omitempty"`
	ManagedAt          *string `json:"managed_at,omitempty"`
	// Numeric overrides stay off the policy JSON. Mode is the operator control.
	BehavioralMode         string  `json:"behavioral_mode"`
	Capacity               *int    `json:"-"`
	LeakNum                *int    `json:"-"`
	LeakDen                *int    `json:"-"`
	DistinctPathRetentionS *int    `json:"-"`
	CooldownS              *[4]int `json:"-"`
	YellowPairWindowS      *int    `json:"-"`
	YellowQuietS           *int    `json:"-"`
}

// Store defines the interface for policy storage operations
type Store interface {
	GetByHost(host string) (*HostPolicy, error)
	GetByID(id int64) (*HostPolicy, error)
	List() ([]*HostPolicy, error)
	Create(policy *HostPolicy) (*HostPolicy, error)
	Update(id int64, policy *HostPolicy) (*HostPolicy, error)
	Delete(id int64) error
	GetManagedByPack(packName string) ([]*HostPolicy, error)
	Close() error
}

// SQLiteStore implements Store using SQLite
type SQLiteStore struct {
	db *sql.DB
}

// NewSQLiteStore creates a new SQLite store instance
func NewSQLiteStore(databaseURL string) (*SQLiteStore, error) {
	// Parse database URL - handle sqlite:/// prefix
	dbPath := databaseURL
	if strings.HasPrefix(databaseURL, "sqlite:///") {
		dbPath = strings.TrimPrefix(databaseURL, "sqlite:///")
	} else if strings.HasPrefix(databaseURL, "file:") {
		dbPath = strings.TrimPrefix(databaseURL, "file:")
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Enable WAL mode
	if _, err := db.Exec("PRAGMA journal_mode=WAL;"); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to enable WAL mode: %w", err)
	}

	// Set busy timeout
	if _, err := db.Exec("PRAGMA busy_timeout=2000;"); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to set busy timeout: %w", err)
	}

	// Test connection
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return &SQLiteStore{db: db}, nil
}

// GetByHost retrieves a policy by host (exact match, case-insensitive)
func (s *SQLiteStore) GetByHost(host string) (*HostPolicy, error) {
	return s.GetByHostTx(nil, host)
}

// GetByHostTx retrieves a policy by host using an optional transaction
func (s *SQLiteStore) GetByHostTx(tx *sql.Tx, host string) (*HostPolicy, error) {
	host = strings.ToLower(host)
	query := "SELECT " + hostPolicySelectColumns + " FROM host_policies WHERE LOWER(host) = ?"

	var scanner policyScanner
	if tx != nil {
		scanner = tx.QueryRow(query, host)
	} else {
		scanner = s.db.QueryRow(query, host)
	}

	policy, err := scanHostPolicy(scanner)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get policy by host: %w", err)
	}
	return policy, nil
}

// GetByID retrieves a policy by ID
func (s *SQLiteStore) GetByID(id int64) (*HostPolicy, error) {
	policy, err := scanHostPolicy(s.db.QueryRow(
		"SELECT "+hostPolicySelectColumns+" FROM host_policies WHERE id = ?",
		id,
	))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get policy by id: %w", err)
	}
	return policy, nil
}

// List retrieves all policies
func (s *SQLiteStore) List() ([]*HostPolicy, error) {
	rows, err := s.db.Query(
		"SELECT " + hostPolicySelectColumns + " FROM host_policies ORDER BY host",
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list policies: %w", err)
	}
	defer rows.Close()

	var policies []*HostPolicy
	for rows.Next() {
		policy, err := scanHostPolicy(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan policy: %w", err)
		}
		policies = append(policies, policy)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating policies: %w", err)
	}

	return policies, nil
}

// Create creates a new policy
func (s *SQLiteStore) Create(policy *HostPolicy) (*HostPolicy, error) {
	// Normalize host to lowercase
	host := strings.ToLower(strings.TrimSpace(policy.Host))
	if host == "" {
		return nil, fmt.Errorf("host cannot be empty")
	}

	now := time.Now().UTC().Format(time.RFC3339)

	var notes sql.NullString
	if policy.Notes != nil {
		notes = sql.NullString{String: *policy.Notes, Valid: true}
	}
	behavioral, err := behavioralArgs(policy)
	if err != nil {
		return nil, err
	}

	result, err := s.db.Exec(
		"INSERT INTO host_policies (host, killswitch_required, gatekeeper_required, notes, created_at, updated_at, behavioral_mode, capacity, leak_num, leak_den, distinct_path_retention_s, cooldown_s, yellow_pair_window_s, yellow_quiet_s) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		host,
		policy.KillswitchRequired,
		policy.GatekeeperRequired,
		notes,
		now,
		now,
		behavioral.mode,
		behavioral.capacity,
		behavioral.leakNum,
		behavioral.leakDen,
		behavioral.retention,
		behavioral.cooldown,
		behavioral.yellowPair,
		behavioral.yellowQuiet,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create policy: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to get last insert id: %w", err)
	}

	return s.GetByID(id)
}

// Update updates an existing policy
func (s *SQLiteStore) Update(id int64, policy *HostPolicy) (*HostPolicy, error) {
	// Normalize host to lowercase if provided
	host := strings.ToLower(strings.TrimSpace(policy.Host))
	if host == "" {
		return nil, fmt.Errorf("host cannot be empty")
	}

	now := time.Now().UTC().Format(time.RFC3339)

	var notes sql.NullString
	if policy.Notes != nil {
		notes = sql.NullString{String: *policy.Notes, Valid: true}
	}
	behavioral, err := behavioralArgs(policy)
	if err != nil {
		return nil, err
	}

	_, err = s.db.Exec(
		"UPDATE host_policies SET host = ?, killswitch_required = ?, gatekeeper_required = ?, notes = ?, updated_at = ?, behavioral_mode = ?, capacity = ?, leak_num = ?, leak_den = ?, distinct_path_retention_s = ?, cooldown_s = ?, yellow_pair_window_s = ?, yellow_quiet_s = ? WHERE id = ?",
		host,
		policy.KillswitchRequired,
		policy.GatekeeperRequired,
		notes,
		now,
		behavioral.mode,
		behavioral.capacity,
		behavioral.leakNum,
		behavioral.leakDen,
		behavioral.retention,
		behavioral.cooldown,
		behavioral.yellowPair,
		behavioral.yellowQuiet,
		id,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to update policy: %w", err)
	}

	return s.GetByID(id)
}

// UpdateBehavioralMode sets only the behavioral mode. Pack-owned columns stay put.
// mode must be shadow, enforce, or disabled.
func (s *SQLiteStore) UpdateBehavioralMode(id int64, mode string) (*HostPolicy, error) {
	stored, err := modeForStorage(mode)
	if err != nil {
		return nil, err
	}
	if !stored.Valid {
		return nil, fmt.Errorf("%w: empty", ErrUnknownBehavioralMode)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	result, err := s.db.Exec(
		"UPDATE host_policies SET behavioral_mode = ?, updated_at = ? WHERE id = ?",
		stored,
		now,
		id,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to update behavioral mode: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("failed to update behavioral mode: %w", err)
	}
	if rows == 0 {
		return nil, fmt.Errorf("policy not found")
	}
	return s.GetByID(id)
}

// Delete deletes a policy by ID
func (s *SQLiteStore) Delete(id int64) error {
	result, err := s.db.Exec("DELETE FROM host_policies WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to delete policy: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("policy not found")
	}

	return nil
}

// GetManagedByPack retrieves all managed policies for a specific pack
func (s *SQLiteStore) GetManagedByPack(packName string) ([]*HostPolicy, error) {
	return s.GetManagedByPackTx(nil, packName)
}

// GetManagedByPackTx retrieves all managed policies for a specific pack using an optional transaction
func (s *SQLiteStore) GetManagedByPackTx(tx *sql.Tx, packName string) ([]*HostPolicy, error) {
	query := "SELECT " + hostPolicySelectColumns + " FROM host_policies WHERE managed = 1 AND managed_pack = ? ORDER BY host"

	var rows *sql.Rows
	var err error
	if tx != nil {
		rows, err = tx.Query(query, packName)
	} else {
		rows, err = s.db.Query(query, packName)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query managed policies: %w", err)
	}
	defer rows.Close()

	var policies []*HostPolicy
	for rows.Next() {
		policy, err := scanHostPolicy(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan policy: %w", err)
		}
		policies = append(policies, policy)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating policies: %w", err)
	}

	return policies, nil
}

// BeginTx starts a new database transaction
func (s *SQLiteStore) BeginTx() (*sql.Tx, error) {
	return s.db.Begin()
}

// CreateManagedPolicyTx creates a new managed policy within a transaction
func (s *SQLiteStore) CreateManagedPolicyTx(tx *sql.Tx, policy *HostPolicy) error {
	host := strings.ToLower(strings.TrimSpace(policy.Host))
	if host == "" {
		return fmt.Errorf("host cannot be empty")
	}

	now := time.Now().UTC().Format(time.RFC3339)

	var notes sql.NullString
	if policy.Notes != nil {
		notes = sql.NullString{String: *policy.Notes, Valid: true}
	}

	var managedPack, managedKey, managedName, managedDescription, managedAt sql.NullString
	var managedVersion sql.NullInt64

	if policy.ManagedPack != nil {
		managedPack = sql.NullString{String: *policy.ManagedPack, Valid: true}
	}
	if policy.ManagedKey != nil {
		managedKey = sql.NullString{String: *policy.ManagedKey, Valid: true}
	}
	if policy.ManagedVersion != nil {
		managedVersion = sql.NullInt64{Int64: int64(*policy.ManagedVersion), Valid: true}
	}
	if policy.ManagedName != nil {
		managedName = sql.NullString{String: *policy.ManagedName, Valid: true}
	}
	if policy.ManagedDescription != nil {
		managedDescription = sql.NullString{String: *policy.ManagedDescription, Valid: true}
	}
	if policy.ManagedAt != nil {
		managedAt = sql.NullString{String: *policy.ManagedAt, Valid: true}
	}

	managed := 0
	if policy.Managed {
		managed = 1
	}

	_, err := tx.Exec(
		"INSERT INTO host_policies (host, killswitch_required, gatekeeper_required, notes, created_at, updated_at, managed, managed_pack, managed_key, managed_version, managed_name, managed_description, managed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		host,
		policy.KillswitchRequired,
		policy.GatekeeperRequired,
		notes,
		now,
		now,
		managed,
		managedPack,
		managedKey,
		managedVersion,
		managedName,
		managedDescription,
		managedAt,
	)
	return err
}

// UpdateManagedPolicyTx updates an existing managed policy within a transaction
func (s *SQLiteStore) UpdateManagedPolicyTx(tx *sql.Tx, id int64, policy *HostPolicy) error {
	now := time.Now().UTC().Format(time.RFC3339)

	var notes sql.NullString
	if policy.Notes != nil {
		notes = sql.NullString{String: *policy.Notes, Valid: true}
	}

	var managedPack, managedKey, managedName, managedDescription, managedAt sql.NullString
	var managedVersion sql.NullInt64

	if policy.ManagedPack != nil {
		managedPack = sql.NullString{String: *policy.ManagedPack, Valid: true}
	}
	if policy.ManagedKey != nil {
		managedKey = sql.NullString{String: *policy.ManagedKey, Valid: true}
	}
	if policy.ManagedVersion != nil {
		managedVersion = sql.NullInt64{Int64: int64(*policy.ManagedVersion), Valid: true}
	}
	if policy.ManagedName != nil {
		managedName = sql.NullString{String: *policy.ManagedName, Valid: true}
	}
	if policy.ManagedDescription != nil {
		managedDescription = sql.NullString{String: *policy.ManagedDescription, Valid: true}
	}
	if policy.ManagedAt != nil {
		managedAt = sql.NullString{String: *policy.ManagedAt, Valid: true}
	}

	managed := 0
	if policy.Managed {
		managed = 1
	}

	_, err := tx.Exec(
		"UPDATE host_policies SET killswitch_required = ?, gatekeeper_required = ?, notes = ?, updated_at = ?, managed = ?, managed_pack = ?, managed_key = ?, managed_version = ?, managed_name = ?, managed_description = ?, managed_at = ? WHERE id = ?",
		policy.KillswitchRequired,
		policy.GatekeeperRequired,
		notes,
		now,
		managed,
		managedPack,
		managedKey,
		managedVersion,
		managedName,
		managedDescription,
		managedAt,
		id,
	)
	return err
}

// DeleteTx deletes a policy by ID within a transaction
func (s *SQLiteStore) DeleteTx(tx *sql.Tx, id int64) error {
	result, err := tx.Exec("DELETE FROM host_policies WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to delete policy: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("policy not found")
	}

	return nil
}

// Close closes the database connection
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}
