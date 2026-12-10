package outbox

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/maratdev0210/grading-platform/internal/auth"
)

func TestRabbitPublisherConfirmsPersistentMessage(t *testing.T) {
	url := os.Getenv("RABBITMQ_TEST_URL")
	if url == "" {
		t.Skip("set RABBITMQ_TEST_URL for the local RabbitMQ integration test")
	}
	token, _, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	queue := "grading.test." + token[:16]
	publisher, err := newRabbitPublisher(url, queue)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := publisher.channel.QueueDelete(queue, false, false, false); err != nil {
			t.Errorf("delete test queue: %v", err)
		}
		if err := publisher.Close(); err != nil {
			t.Errorf("close RabbitMQ publisher: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := publisher.Publish(ctx, "test-event", []byte(`{"runId":"test-run"}`)); err != nil {
		t.Fatal(err)
	}
	message, ok, err := publisher.channel.Get(queue, false)
	if err != nil || !ok {
		t.Fatalf("read confirmed message: found=%v, error=%v", ok, err)
	}
	if message.MessageId != "test-event" || message.ContentType != "application/json" || string(message.Body) != `{"runId":"test-run"}` {
		t.Fatalf("unexpected message: id=%q type=%q body=%q", message.MessageId, message.ContentType, message.Body)
	}
	if err := message.Ack(false); err != nil {
		t.Fatal(err)
	}
}
