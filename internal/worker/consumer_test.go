package worker

import (
	"context"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
)

type testAcknowledgement struct {
	acked    bool
	rejected bool
}

func (a *testAcknowledgement) Ack(_ uint64, _ bool) error {
	a.acked = true
	return nil
}

func (a *testAcknowledgement) Nack(_ uint64, _, _ bool) error { return nil }

func (a *testAcknowledgement) Reject(_ uint64, _ bool) error {
	a.rejected = true
	return nil
}

type finishedEvaluator struct{}

func (finishedEvaluator) Evaluate(context.Context, string) error { return ErrRunFinished }

func TestConsumerAcknowledgesCompletedRunAndRejectsBadEvent(t *testing.T) {
	ack := &testAcknowledgement{}
	delivery := amqp.Delivery{
		Acknowledger: ack, DeliveryTag: 1,
		Body: []byte(`{"schemaVersion":1,"runId":"00000000-0000-0000-0000-000000000001"}`),
	}
	if err := handleDelivery(context.Background(), delivery, finishedEvaluator{}); err != nil || !ack.acked || ack.rejected {
		t.Fatalf("finished run acknowledgement: %+v, %v", ack, err)
	}
	bad := &testAcknowledgement{}
	delivery.Acknowledger = bad
	delivery.Body = []byte(`{"schemaVersion":2,"runId":"bad"}`)
	if err := handleDelivery(context.Background(), delivery, finishedEvaluator{}); err != nil || bad.acked || !bad.rejected {
		t.Fatalf("invalid event rejection: %+v, %v", bad, err)
	}
	if _, err := decodeEvent([]byte(`{"schemaVersion":1,"runId":"00000000-0000-0000-0000-000000000001"} {}`)); err == nil {
		t.Fatal("multiple JSON values accepted")
	}
}
