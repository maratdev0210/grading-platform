package outbox

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maratdev0210/grading-platform/internal/auth"
	"github.com/maratdev0210/grading-platform/internal/submissions"
)

type recordingPublisher struct {
	eventID string
	payload []byte
	fail    bool
}

func (p *recordingPublisher) Publish(_ context.Context, eventID string, payload []byte) error {
	p.eventID, p.payload = eventID, payload
	if p.fail {
		return errors.New("broker unavailable")
	}
	return nil
}

func TestPostgresOutboxRetriesAfterPublishFailure(t *testing.T) {
	dsn := os.Getenv("SUBMISSIONS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SUBMISSIONS_TEST_DATABASE_URL for the local PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM submissions.outbox_events WHERE published_at IS NULL`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Skip("local database has pending events; avoid publishing unrelated data")
	}
	token, _, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	user, err := auth.NewPostgresStore(pool).CreateUser(ctx, "test_outbox_"+token[:16], "test-hash")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		for _, query := range []string{
			`DELETE FROM submissions.outbox_events WHERE run_id IN
				(SELECT r.id FROM submissions.evaluation_runs r JOIN submissions.submissions s ON s.id=r.submission_id WHERE s.owner_id=$1)`,
			`DELETE FROM submissions.evaluation_runs WHERE submission_id IN
				(SELECT id FROM submissions.submissions WHERE owner_id=$1)`,
			`DELETE FROM submissions.submissions WHERE owner_id=$1`,
			`DELETE FROM submissions.users WHERE id=$1`,
		} {
			if _, err := pool.Exec(cleanupCtx, query, user.ID); err != nil {
				t.Errorf("clean up outbox test: %v", err)
			}
		}
	})
	accepted, err := submissions.NewPostgresStore(pool).Create(ctx, user.ID,
		submissions.CreateRequest{TaskID: "maximum", TaskVersion: 1, Language: "python", Source: "print(7)\n"}, "outbox-key")
	if err != nil {
		t.Fatal(err)
	}
	store := NewPostgresStore(pool)
	publisher := &recordingPublisher{fail: true}
	delivered, err := store.DeliverOne(ctx, publisher)
	if !delivered || err == nil || publisher.eventID == "" {
		t.Fatalf("failed publish: delivered=%v, error=%v, event=%q", delivered, err, publisher.eventID)
	}
	var attempts int
	var published bool
	if err := pool.QueryRow(ctx, `SELECT publish_attempts, published_at IS NOT NULL
		FROM submissions.outbox_events WHERE run_id=$1`, accepted.RunID).Scan(&attempts, &published); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || published {
		t.Fatalf("failed event state: attempts=%d published=%v", attempts, published)
	}
	publisher.fail = false
	delivered, err = store.DeliverOne(ctx, publisher)
	if !delivered || err != nil {
		t.Fatalf("retry publish: delivered=%v, error=%v", delivered, err)
	}
	if err := pool.QueryRow(ctx, `SELECT publish_attempts, published_at IS NOT NULL
		FROM submissions.outbox_events WHERE run_id=$1`, accepted.RunID).Scan(&attempts, &published); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || !published {
		t.Fatalf("confirmed event state: attempts=%d published=%v", attempts, published)
	}
	delivered, err = store.DeliverOne(ctx, publisher)
	if delivered || err != nil {
		t.Fatalf("empty outbox: delivered=%v, error=%v", delivered, err)
	}
}
