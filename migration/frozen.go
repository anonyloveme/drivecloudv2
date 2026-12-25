package migration

// Frozen additive schema v1. Do not modify released steps.
const frozenBase = `
	CREATE TABLE IF NOT EXISTS files (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		message_id INTEGER,
		filename TEXT NOT NULL,
		path TEXT DEFAULT '/',
		size INTEGER DEFAULT 0,
		mime_type TEXT,
		share_token TEXT UNIQUE,
		is_folder BOOLEAN DEFAULT 0,
		thumb_path TEXT,
		owner TEXT DEFAULT '',
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		deleted_at DATETIME,
		share_password TEXT,
		share_views INTEGER DEFAULT 0,
		share_downloads INTEGER DEFAULT 0,
		share_expires_at DATETIME
	);

	CREATE TABLE IF NOT EXISTS settings (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS sessions (
		token TEXT PRIMARY KEY,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		username TEXT DEFAULT '',
		expires_at DATETIME
	);

	CREATE TABLE IF NOT EXISTS share_sessions (
		token TEXT PRIMARY KEY,
		share_token TEXT NOT NULL,
		expires_at DATETIME NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_share_sessions_share ON share_sessions(share_token);
	CREATE INDEX IF NOT EXISTS idx_share_sessions_expires ON share_sessions(expires_at);

	CREATE TABLE IF NOT EXISTS tg_sessions (
		session_id TEXT PRIMARY KEY,
		data BLOB NOT NULL,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS child_accounts (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		username TEXT UNIQUE NOT NULL,
		password_hash TEXT NOT NULL,
		api_key TEXT UNIQUE,
		webdav_enabled INTEGER DEFAULT 1,
		api_enabled INTEGER DEFAULT 1,
		force_password_change INTEGER DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS passkeys (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		username TEXT NOT NULL,
		credential_id BLOB UNIQUE NOT NULL,
		public_key BLOB NOT NULL,
		attestation_type TEXT,
		aaguid BLOB,
		sign_count INTEGER DEFAULT 0,
		transports TEXT,
		name TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS file_parts (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		file_id INTEGER NOT NULL,
		message_id INTEGER NOT NULL,
		part_index INTEGER NOT NULL,
		size INTEGER NOT NULL,
		FOREIGN KEY(file_id) REFERENCES files(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS upload_tasks (
		id TEXT PRIMARY KEY,
		filename TEXT NOT NULL,
		owner TEXT NOT NULL,
		overwrite BOOLEAN DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS upload_chunks (
		task_id TEXT NOT NULL,
		chunk_index INTEGER NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (task_id, chunk_index)
	);

	CREATE TABLE IF NOT EXISTS user_settings (
		username TEXT NOT NULL,
		key TEXT NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (username, key)
	);

	CREATE TABLE IF NOT EXISTS audit_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		ts DATETIME NOT NULL,
		actor TEXT,
		action TEXT NOT NULL,
		target TEXT,
		status TEXT,
		ip TEXT,
		ua TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_audit_log_ts ON audit_log(ts);
	CREATE INDEX IF NOT EXISTS idx_audit_log_actor ON audit_log(actor);

	CREATE INDEX IF NOT EXISTS idx_files_path ON files(path);
	CREATE INDEX IF NOT EXISTS idx_files_filename ON files(filename);
	CREATE INDEX IF NOT EXISTS idx_files_owner_path ON files(owner, path, filename);
	CREATE INDEX IF NOT EXISTS idx_files_message_id ON files(message_id);
	CREATE INDEX IF NOT EXISTS idx_passkeys_username ON passkeys(username);
	CREATE INDEX IF NOT EXISTS idx_file_parts_file_id ON file_parts(file_id);
	`
