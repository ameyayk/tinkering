-- Schema applied by Migrate on startup. Every statement is idempotent.
-- This is the runnable form of DB-Specs/model.sql: the same tables, without
-- CREATE DATABASE and without the admin seed (the service seeds the admin).
-- Statements are split on semicolons, so comments must not contain them.

CREATE TABLE IF NOT EXISTS users (
  id            CHAR(36)      NOT NULL,
  email         VARCHAR(320)  NOT NULL,
  user_name     VARCHAR(64)   NOT NULL,
  role          ENUM('USER','ADMIN') NOT NULL DEFAULT 'USER',
  password_hash VARCHAR(255)  NULL,
  created_at    DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
                              ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_users_email     (email),
  UNIQUE KEY uq_users_user_name (user_name),
  CONSTRAINT ck_users_password_admin_only
    CHECK (password_hash IS NULL OR role = 'ADMIN')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS user_identities (
  provider          ENUM('google','github') NOT NULL,
  provider_subject  VARCHAR(255) NOT NULL,
  user_id           CHAR(36)     NOT NULL,
  created_at        DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  last_login_at     DATETIME(3)  NULL,
  PRIMARY KEY (provider, provider_subject),
  KEY ix_identities_user (user_id),
  CONSTRAINT fk_identities_user
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS todos (
  id           CHAR(36)      NOT NULL,
  title        VARCHAR(200)  NOT NULL,
  summary      TEXT          NULL,
  status       ENUM('CREATED','IN_PROGRESS','BLOCKED','DONE')
                             NOT NULL DEFAULT 'CREATED',
  assignee_id  CHAR(36)      NOT NULL,
  created_by   CHAR(36)      NOT NULL,
  due_by       DATETIME(3)   NULL,
  created_at   DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at   DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
                             ON UPDATE CURRENT_TIMESTAMP(3),
  version      INT UNSIGNED  NOT NULL DEFAULT 1,
  PRIMARY KEY (id),
  CONSTRAINT fk_todos_assignee   FOREIGN KEY (assignee_id) REFERENCES users(id),
  CONSTRAINT fk_todos_created_by FOREIGN KEY (created_by)  REFERENCES users(id),
  CONSTRAINT ck_todos_title_not_blank CHECK (CHAR_LENGTH(TRIM(title)) > 0),
  KEY ix_todos_assignee_created        (assignee_id, created_at),
  KEY ix_todos_assignee_status_created (assignee_id, status, created_at),
  KEY ix_todos_assignee_due            (assignee_id, due_by),
  KEY ix_todos_status_created          (status, created_at),
  KEY ix_todos_due                     (due_by)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS todo_events (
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS admin_audit (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  actor_id    CHAR(36)     NOT NULL,
  action      ENUM('TOKEN_REVOKED','TOKEN_RESTORED',
                   'USER_REVOKED','USER_RESTORED',
                   'TODO_REASSIGNED') NOT NULL,
  target_id   VARCHAR(64)  NOT NULL,
  reason      VARCHAR(500) NULL,
  occurred_at DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY ix_audit_target (target_id, occurred_at),
  KEY ix_audit_actor  (actor_id, occurred_at),
  CONSTRAINT fk_audit_actor FOREIGN KEY (actor_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
