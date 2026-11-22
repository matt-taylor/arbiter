-- Behavioral breach record. The writer applies this on its own startup.
-- These tables are not partitioned and are not in telemetry_partitions.sh.

CREATE TABLE IF NOT EXISTS bp_case (
  client_ip        VARCHAR(45)  NOT NULL,
  policy_host      VARCHAR(253) NOT NULL,
  activated_at_ms  BIGINT       NOT NULL,
  deadline_ms      BIGINT       NOT NULL,
  reason           VARCHAR(64)  NOT NULL DEFAULT '',
  mode             VARCHAR(32)  NOT NULL DEFAULT '',
  escalation       VARCHAR(32)  NOT NULL DEFAULT '',
  attempts         INT UNSIGNED NOT NULL DEFAULT 0,
  would_block      INT UNSIGNED NOT NULL DEFAULT 0,
  arbiter_deny     INT UNSIGNED NOT NULL DEFAULT 0,
  killswitch       INT UNSIGNED NOT NULL DEFAULT 0,
  other_count      INT UNSIGNED NOT NULL DEFAULT 0,
  first_would_block INT UNSIGNED NULL,
  dominant_node    VARCHAR(253) NOT NULL DEFAULT '',
  source           VARCHAR(16)  NOT NULL,
  PRIMARY KEY (client_ip, policy_host, activated_at_ms),
  INDEX idx_bp_case_activated (activated_at_ms)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS bp_outcome_hour (
  activated_at_ms BIGINT       NOT NULL,
  hour_start_ms   BIGINT       NOT NULL,
  policy_host     VARCHAR(253) NOT NULL,
  node            VARCHAR(253) NOT NULL,
  client_ip       VARCHAR(45)  NOT NULL,
  outcome         VARCHAR(32)  NOT NULL,
  count           INT UNSIGNED NOT NULL,
  PRIMARY KEY (activated_at_ms, hour_start_ms, policy_host, node, client_ip, outcome),
  INDEX idx_bp_hour_range (hour_start_ms, policy_host)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS bp_writer_cursor (
  stream     VARCHAR(64) NOT NULL,
  cursor_ms  BIGINT      NOT NULL,
  PRIMARY KEY (stream)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS bp_loki_hole (
  chunk_start_ms BIGINT       NOT NULL,
  chunk_end_ms   BIGINT       NOT NULL,
  reason         VARCHAR(255) NOT NULL,
  PRIMARY KEY (chunk_start_ms, chunk_end_ms)
) ENGINE=InnoDB;
