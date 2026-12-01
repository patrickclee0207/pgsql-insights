package collector

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestReviewGapsOnPostgres runs the four findings against a real PostgreSQL.
//
// It is skipped unless PGSI_TEST_DSN is set, so `go test ./...` stays green
// on a machine with no server. VALIDATION.md records the command that starts
// one and the result of the run that did.
func TestReviewGapsOnPostgres(t *testing.T) {
	dsn := os.Getenv("PGSI_TEST_DSN")
	if dsn == "" {
		t.Skip("PGSI_TEST_DSN is not set")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	// A previous timed-out run can leave a prepared transaction, and a logical
	// slot waits for every open transaction, so clear both before setup.
	_, _ = db.ExecContext(ctx, `ROLLBACK PREPARED 'pgsi_gap'`)
	if _, err := db.ExecContext(ctx, `SELECT pg_drop_replication_slot('pgsi_gap_logical')`); err != nil && !strings.Contains(err.Error(), "does not exist") {
		t.Logf("drop leftover slot: %v", err)
	}

	if _, err := db.ExecContext(ctx, `DROP SEQUENCE IF EXISTS orders_id_seq`); err != nil {
		t.Fatalf("drop sequence: %v", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE SEQUENCE orders_id_seq AS integer MAXVALUE 2147483647`); err != nil {
		t.Fatalf("create sequence: %v", err)
	}
	if _, err := db.ExecContext(ctx, `SELECT setval('orders_id_seq', 2000000000)`); err != nil {
		t.Fatalf("setval: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP SEQUENCE IF EXISTS orders_id_seq`)
	})

	// The logical slot waits until every concurrent transaction ends, so it is
	// created before the held-open transaction and the prepared transaction.
	slot := false
	if _, err := db.ExecContext(ctx, `SELECT pg_create_logical_replication_slot('pgsi_gap_logical', 'test_decoding')`); err != nil && !strings.Contains(err.Error(), "already exists") {
		t.Logf("logical slot unavailable (%v)", err)
	} else {
		slot = true
		t.Cleanup(func() {
			_, _ = db.ExecContext(context.Background(), `SELECT pg_drop_replication_slot('pgsi_gap_logical')`)
		})
	}

	hold, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("hold open: %v", err)
	}
	t.Cleanup(func() { _ = hold.Close() })
	holdTx, err := hold.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("hold begin: %v", err)
	}
	if _, err := holdTx.ExecContext(ctx, `SELECT txid_current()`); err != nil {
		t.Fatalf("hold txid: %v", err)
	}
	t.Cleanup(func() { _ = holdTx.Rollback() })

	prepared := false
	prepConn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("prep conn: %v", err)
	}
	t.Cleanup(func() { _ = prepConn.Close() })
	if _, err := prepConn.ExecContext(ctx, `BEGIN`); err != nil {
		t.Fatalf("prepare begin: %v", err)
	}
	if _, err := prepConn.ExecContext(ctx, `SELECT txid_current()`); err != nil {
		_, _ = prepConn.ExecContext(ctx, `ROLLBACK`)
		t.Fatalf("prepare txid: %v", err)
	}
	if _, err := prepConn.ExecContext(ctx, `PREPARE TRANSACTION 'pgsi_gap'`); err != nil {
		_, _ = prepConn.ExecContext(ctx, `ROLLBACK`)
		t.Logf("prepared transaction unavailable (%v); the backend holder still covers xmin", err)
	} else {
		prepared = true
		t.Cleanup(func() {
			_, _ = db.ExecContext(context.Background(), `ROLLBACK PREPARED 'pgsi_gap'`)
		})
	}

	op := &pgOpener{dsn: dsn}
	tgt := Target{Namespace: "db", Cluster: "pg", Pod: "pg-1", Role: "primary", Source: SourceSQL, PGMajor: 16, Address: "127.0.0.1:5432"}
	cfg := SQLConfig{StatementTimeout: 5 * time.Second, Now: func() time.Time { return fixedClock }}

	t.Run("sequence", func(t *testing.T) {
		res, err := NewSequencesCollector(op, cfg).Collect(ctx, tgt)
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		var hit bool
		for _, s := range res.Samples {
			if s.Metric == MetricSequenceNearMax && s.Labels["sequencename"] == "orders_id_seq" && s.Labels["data_type"] == "integer" && s.Value == 1 {
				hit = true
			}
		}
		if !hit {
			t.Fatalf("orders_id_seq did not fire sequence_near_max\n%v", res.Samples)
		}
		if op.lastTimeout != 5*time.Second {
			t.Errorf("statement_timeout seen by the opener = %s, want 5s", op.lastTimeout)
		}
	})

	t.Run("xmin", func(t *testing.T) {
		c := NewXminCollector(op, cfg)
		c.hasWarn = true
		c.warnAge = 0
		res, err := c.Collect(ctx, tgt)
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		kinds := map[string]bool{}
		for _, s := range res.Samples {
			if s.Metric == MetricXminHolder {
				kinds[s.Labels["holder_kind"]] = true
				t.Logf("holder %s %s age=%v detail=%s", s.Labels["holder_kind"], s.Labels["holder_id"], s.Value, s.Labels["detail"])
			}
		}
		if !kinds["backend"] {
			t.Fatalf("no backend holder; samples=%v", res.Samples)
		}
		if prepared && !kinds["prepared"] {
			t.Errorf("prepared transaction did not appear as a holder: %v", kinds)
		}
		if slot && !kinds["replication_slot"] {
			t.Errorf("logical slot did not appear as a holder: %v", kinds)
		}
	})

	t.Run("setup", func(t *testing.T) {
		sres, err := NewSettingsCollector(op, cfg).Collect(ctx, tgt)
		if err != nil {
			t.Fatalf("settings: %v", err)
		}
		var state string
		for _, s := range sres.Samples {
			if s.Metric == MetricStatementsSetup && s.Labels["datname"] == "postgres" {
				state = s.Labels["state"]
			}
		}
		if state != SetupNotPreloaded && state != SetupNotCreated {
			t.Fatalf("postgres setup state = %q, want not_preloaded or not_created", state)
		}
		t.Logf("settings classified postgres as %s", state)

		stRes, err := NewStatementsCollector(op, cfg).Collect(ctx, tgt)
		if err != nil {
			t.Fatalf("statements returned an error for a missing extension: %v", err)
		}
		if len(stRes.Samples) != 1 || stRes.Samples[0].Labels["state"] == "" || stRes.Samples[0].Labels["state"] == SetupReady {
			t.Fatalf("statements setup sample = %+v", stRes.Samples)
		}
		t.Logf("statements collector state=%s", stRes.Samples[0].Labels["state"])
	})
}

// pgOpener is a SQLOpener over one DSN, used only by the integration test.
// It applies statement_timeout inside the transaction the way a production
// opener must, so the test can see the config reach the server.
type pgOpener struct {
	dsn         string
	lastTimeout time.Duration
}

func (o *pgOpener) Begin(ctx context.Context, _ Target, cfg SQLConfig) (Tx, error) {
	cfg = cfg.withDefaults()
	o.lastTimeout = cfg.StatementTimeout
	db, err := sql.Open("pgx", o.dsn)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	ms := cfg.StatementTimeout.Milliseconds()
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", ms)); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		return nil, err
	}
	return &pgTx{tx: tx, db: db}, nil
}

type pgTx struct {
	tx *sql.Tx
	db *sql.DB
}

func (p *pgTx) Query(ctx context.Context, query string) ([]Row, error) {
	rows, err := p.tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []Row
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := Row{}
		for i, c := range cols {
			if vals[i] == nil {
				row[c] = ""
				continue
			}
			switch v := vals[i].(type) {
			case []byte:
				row[c] = string(v)
			default:
				row[c] = fmt.Sprint(v)
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (p *pgTx) Commit() error {
	err := p.tx.Commit()
	_ = p.db.Close()
	return err
}

func (p *pgTx) Rollback() error {
	err := p.tx.Rollback()
	_ = p.db.Close()
	return err
}
