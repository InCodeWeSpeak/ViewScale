// Store: the app server's database: one SQLite file, its schema brought
// up to date at start from its migrations.

package common

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"slices"
	"strings"

	_ "modernc.org/sqlite"
)

// OpenStore is the database at path, made if it is not there, with foreign keys
// enforced. WAL lets reads run while one write does; a
// write waits up to five seconds for another rather than failing, and takes
// its lock when it begins, so two transactions never deadlock upgrading.
func OpenStore(ctx context.Context, path string) (*sql.DB, error) {
	q := url.Values{}
	for _, p := range []string{"foreign_keys(1)", "journal_mode(WAL)", "busy_timeout(5000)", "synchronous(NORMAL)"} {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate")
	// The path as it is, not as a file: URI, which would read %, # and ? in
	// it as its own. The driver takes its settings after the one ?.
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("open %s: a database path has no ? in it", path)
	}
	db, err := sql.Open("sqlite", path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}

// migrationFiles is the schema's history, inside the program.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrate applies, in name order, each .sql file in migrations not applied
// yet, each in a transaction of its own. What is applied is kept in
// migrations.
func Migrate(ctx context.Context, db *sql.DB) ([]string, error) {
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS migrations(
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT UNIQUE,
		applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)`); err != nil {
		return nil, err
	}
	applied := map[string]bool{}
	rows, err := db.QueryContext(ctx, "SELECT name FROM migrations")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		applied[name] = true
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	names, err := fs.Glob(migrations, "*.sql")
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	var done []string
	for _, name := range names {
		if applied[name] {
			continue
		}
		body, err := fs.ReadFile(migrations, name)
		if err != nil {
			return done, err
		}
		if err := apply(ctx, db, name, string(body)); err != nil {
			return done, fmt.Errorf("migration %s: %w", name, err)
		}
		done = append(done, name)
	}
	// Every Policy write works its hash out in the same transaction; one left
	// without, by a migration, is worked out here, once, rather than on a read.
	policies, err := Rows(ctx, db, "SELECT id FROM policies WHERE COALESCE(hash,'')=''")
	if err != nil {
		return done, err
	}
	for _, p := range policies {
		id, _ := p.String("id")
		if _, err := Rehash(ctx, db, id); err != nil {
			return done, err
		}
	}
	return done, nil
}

// apply runs one migration on a connection of its own with foreign keys off,
// as SQLite asks of a change that rebuilds a table others point at: dropping
// the old table would otherwise delete, or null, every row pointing at it.
// What the migration leaves is checked before it commits, so a broken
// reference is refused rather than kept.
func apply(ctx context.Context, db *sql.DB, name, body string) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return err
	}
	defer func() {
		if _, on := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA foreign_keys=ON"); on != nil && err == nil {
			err = on
		}
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if strings.TrimSpace(body) != "" {
		if _, err := tx.ExecContext(ctx, body); err != nil {
			return err
		}
	}
	broken, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	bad := broken.Next()
	if err := broken.Close(); err != nil {
		return err
	}
	if bad {
		return fmt.Errorf("it leaves a reference to a row that is not there")
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO migrations (name) VALUES (?)", name); err != nil {
		return err
	}
	return tx.Commit()
}

// RunSQL is `app-server sql -db FILE -command "..."`: statements, separated by a
// semicolon at the end of a line, run against the database in order, each
// one's rows written out as a JSON list of lists.
func RunSQL(args []string) error {
	fs := flag.NewFlagSet("sql", flag.ContinueOnError)
	path := fs.String("db", DefaultDB, "the SQLite file")
	command := fs.String("command", "", "the statements")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	db, err := OpenStore(ctx, *path)
	if err != nil {
		return err
	}
	defer db.Close()
	out := [][]*Row{}
	for _, stmt := range strings.Split(*command, ";\n") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		rows, err := Rows(ctx, db, stmt)
		if err != nil {
			return err
		}
		if rows == nil {
			rows = []*Row{}
		}
		out = append(out, rows)
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

// InTx is do in one transaction, committed when do returns nil and rolled
// back otherwise. It takes the database's write lock when it begins: a write
// and what is worked out from it are never apart.
func InTx(ctx context.Context, db *sql.DB, do func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Changed is whether a statement changed a row, as ExecContext answered it.
func Changed(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n != 0, err
}
