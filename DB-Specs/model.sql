-- =====================================================================
-- Todo service: relational model (MariaDB 10.6+ / MySQL 8 compatible)
-- =====================================================================
-- Conventions
--   * IDs are UUIDs stored as CHAR(36). Switch to BINARY(16) with
--     UUID_TO_BIN/BIN_TO_UUID if index size matters at scale.
--   * Every timestamp is stored in UTC as DATETIME(3). The Go service
--     always writes UTC; the API speaks RFC 3339.
--   * The Go service enforces status transitions and role rules. The
--     schema enforces the invariants that must hold whatever the code does.
-- =====================================================================

CREATE DATABASE IF NOT EXISTS todo_app
  CHARACTER SET utf8mb4
  COLLATE utf8mb4_unicode_ci;

USE todo_app;

-- ---------------------------------------------------------------------
-- users: one row per person (admin or normal user)
-- ---------------------------------------------------------------------
CREATE TABLE users (
  id            CHAR(36)      NOT NULL,
  email         VARCHAR(320)  NOT NULL,
  user_name     VARCHAR(64)   NOT NULL,
  role          ENUM('USER','ADMIN') NOT NULL DEFAULT 'USER',
  -- Set only for the seeded admin (PBKDF2-SHA256). OAuth users have no password.
  password_hash VARCHAR(255)  NULL,
  created_at    DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
                              ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_users_email     (email),
  UNIQUE KEY uq_users_user_name (user_name),
  -- An OAuth-only USER never has a password.
  CONSTRAINT ck_users_password_admin_only
    CHECK (password_hash IS NULL OR role = 'ADMIN')
) ENGINE=InnoDB;

-- ---------------------------------------------------------------------
-- user_identities: links a user to one or more OAuth provider accounts
-- (e.g. the same person signs in with Google and with GitHub)
-- ---------------------------------------------------------------------
CREATE TABLE user_identities (
  provider          ENUM('google','github') NOT NULL,
  provider_subject  VARCHAR(255) NOT NULL,   -- the provider's stable user id ("sub")
  user_id           CHAR(36)     NOT NULL,
  created_at        DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  last_login_at     DATETIME(3)  NULL,
  PRIMARY KEY (provider, provider_subject),
  KEY ix_identities_user (user_id),
  CONSTRAINT fk_identities_user
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB;

-- ---------------------------------------------------------------------
-- todos
-- ---------------------------------------------------------------------
CREATE TABLE todos (
  id           CHAR(36)      NOT NULL,
  title        VARCHAR(200)  NOT NULL,
  summary      TEXT          NULL,
  status       ENUM('CREATED','IN_PROGRESS','BLOCKED','DONE')
                             NOT NULL DEFAULT 'CREATED',
  assignee_id  CHAR(36)      NOT NULL,
  created_by   CHAR(36)      NOT NULL,       -- who created it; never changes
  due_by       DATETIME(3)   NULL,
  created_at   DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at   DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
                             ON UPDATE CURRENT_TIMESTAMP(3),
  version      INT UNSIGNED  NOT NULL DEFAULT 1,  -- optimistic locking, exposed as the ETag
  PRIMARY KEY (id),
  CONSTRAINT fk_todos_assignee
    FOREIGN KEY (assignee_id) REFERENCES users(id),
  CONSTRAINT fk_todos_created_by
    FOREIGN KEY (created_by)  REFERENCES users(id),
  CONSTRAINT ck_todos_title_not_blank CHECK (CHAR_LENGTH(TRIM(title)) > 0),

  -- Index per query pattern (left-most column is always assignee_id,
  -- because a USER's queries are always scoped to themselves):
  --   "all my todos"           -> ix_todos_assignee_created
  --   "my todos by status"     -> ix_todos_assignee_status_created
  --   "my todos due by <date>" -> ix_todos_assignee_due
  --   admin aging report       -> ix_todos_assignee_status_created
  --                               (status <> 'DONE', created_at read from the index)
  KEY ix_todos_assignee_created        (assignee_id, created_at),
  KEY ix_todos_assignee_status_created (assignee_id, status, created_at),
  KEY ix_todos_assignee_due            (assignee_id, due_by),
  -- Admin views across all users.
  KEY ix_todos_status_created          (status, created_at),
  KEY ix_todos_due                     (due_by)
) ENGINE=InnoDB;

-- ---------------------------------------------------------------------
-- todo_events: append-only audit of status changes and reassignments.
-- Not needed by the iteration-1 queries, but it is cheap to write now
-- and makes later reports (cycle time, time blocked) possible.
-- ---------------------------------------------------------------------
CREATE TABLE todo_events (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  todo_id       CHAR(36)     NOT NULL,
  actor_id      CHAR(36)     NOT NULL,
  event_type    ENUM('CREATED','STATUS_CHANGED','REASSIGNED','UPDATED') NOT NULL,
  from_status   ENUM('CREATED','IN_PROGRESS','BLOCKED','DONE') NULL,
  to_status     ENUM('CREATED','IN_PROGRESS','BLOCKED','DONE') NULL,
  from_assignee CHAR(36)     NULL,
  to_assignee   CHAR(36)     NULL,
  occurred_at   DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY ix_events_todo (todo_id, occurred_at),
  CONSTRAINT fk_events_todo  FOREIGN KEY (todo_id)  REFERENCES todos(id) ON DELETE CASCADE,
  CONSTRAINT fk_events_actor FOREIGN KEY (actor_id) REFERENCES users(id)
) ENGINE=InnoDB;

-- ---------------------------------------------------------------------
-- admin_audit: permanent log of admin actions.
-- The token blacklist itself is NOT in MariaDB. Security concern 3 asks
-- for a NoSQL store, so it lives in Aerospike namespace `auth`
-- (see aerospike-model.md, "Token blacklist"). Blacklist entries expire
-- by TTL, so this table keeps the permanent history of who revoked
-- what, and when.
-- ---------------------------------------------------------------------
CREATE TABLE admin_audit (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  actor_id    CHAR(36)     NOT NULL,                 -- the admin
  action      ENUM('TOKEN_REVOKED','TOKEN_RESTORED',
                   'USER_REVOKED','USER_RESTORED',
                   'TODO_REASSIGNED') NOT NULL,
  target_id   VARCHAR(64)  NOT NULL,                 -- jti, user id or todo id
  reason      VARCHAR(500) NULL,
  occurred_at DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY ix_audit_target (target_id, occurred_at),
  KEY ix_audit_actor  (actor_id, occurred_at),
  CONSTRAINT fk_audit_actor FOREIGN KEY (actor_id) REFERENCES users(id)
) ENGINE=InnoDB;
-- Least privilege: the app's DB account gets INSERT and SELECT only on
-- admin_audit, never UPDATE or DELETE, so the log cannot be rewritten:
--   GRANT SELECT, INSERT ON todo_app.admin_audit TO 'svc_app'@'%';

-- ---------------------------------------------------------------------
-- Seed: the admin user (spec 1).
-- The Go service seeds this row itself on first start, from the
-- ADMIN_PASSWORD_HASH secret (PBKDF2-SHA256, made with
-- `go run ./cmd/hashpw`). The INSERT below documents the row's shape.
-- The runnable schema the service applies is
-- code/backend/internal/store/mariadb/schema.sql.
-- ---------------------------------------------------------------------
INSERT INTO users (id, email, user_name, role, password_hash)
VALUES (
  '00000000-0000-0000-0000-000000000001',
  'admin@todo.local',
  'admin',
  'ADMIN',
  'pbkdf2-sha256$600000$<salt>$<key>'
);


-- =====================================================================
-- Query patterns (reference only; the Go repository layer runs these)
-- :me = caller's user id, :now = UTC now from the service
-- =====================================================================

-- Normal user: all todos
-- SELECT * FROM todos
--  WHERE assignee_id = :me
--  ORDER BY created_at DESC
--  LIMIT :limit;

-- Normal user: by status (one or more)
-- SELECT * FROM todos
--  WHERE assignee_id = :me
--    AND status IN (:statuses)
--  ORDER BY created_at DESC
--  LIMIT :limit;

-- Normal user: due by a date (the service turns the date + tz into
-- :due_upper = start of the next day in that zone, as UTC)
-- SELECT * FROM todos
--  WHERE assignee_id = :me
--    AND due_by IS NOT NULL
--    AND due_by < :due_upper
--  ORDER BY due_by ASC
--  LIMIT :limit;

-- Admin: reassign (with optimistic lock)
-- UPDATE todos
--    SET assignee_id = :new_assignee, version = version + 1
--  WHERE id = :todo_id AND version = :expected_version;
-- INSERT INTO todo_events (todo_id, actor_id, event_type, from_assignee, to_assignee)
-- VALUES (:todo_id, :admin_id, 'REASSIGNED', :old_assignee, :new_assignee);

-- Admin: aging report for one user, open todos only.
-- Buckets: [0,1) [1,3) [3,7) [7,14) [14,30) [30,inf) days.
-- The service fills buckets with no rows with count 0.
-- SELECT bucket, COUNT(*) AS cnt
--   FROM (
--     SELECT CASE
--              WHEN age_s <  1*86400 THEN '0-1d'
--              WHEN age_s <  3*86400 THEN '1-3d'
--              WHEN age_s <  7*86400 THEN '3-7d'
--              WHEN age_s < 14*86400 THEN '7-14d'
--              WHEN age_s < 30*86400 THEN '14-30d'
--              ELSE '30d+'
--            END AS bucket
--       FROM (
--         SELECT TIMESTAMPDIFF(SECOND, created_at, :now) AS age_s
--           FROM todos
--          WHERE assignee_id = :user_id
--            AND status <> 'DONE'
--       ) a
--   ) b
--  GROUP BY bucket;
