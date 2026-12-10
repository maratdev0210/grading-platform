package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"regexp"
	"time"

	"github.com/maratdev0210/grading-platform/internal/outbox"
	amqp "github.com/rabbitmq/amqp091-go"
)

var eventRunID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type RunEvaluator interface {
	Evaluate(context.Context, string) error
}

type evaluationEvent struct {
	SchemaVersion int    `json:"schemaVersion"`
	RunID         string `json:"runId"`
}

func Consume(ctx context.Context, rabbitURL string, evaluator RunEvaluator) error {
	connection, err := amqp.Dial(rabbitURL)
	if err != nil {
		return fmt.Errorf("connect worker to RabbitMQ: %w", err)
	}
	defer connection.Close()
	stopWatcher := make(chan struct{})
	defer close(stopWatcher)
	go func() {
		select {
		case <-ctx.Done():
			_ = connection.Close()
		case <-stopWatcher:
		}
	}()
	channel, err := connection.Channel()
	if err != nil {
		return fmt.Errorf("open worker channel: %w", err)
	}
	defer channel.Close()
	if _, err := channel.QueueDeclare(outbox.EvaluationQueue, true, false, false, false,
		amqp.Table{"x-queue-type": "quorum"}); err != nil {
		return fmt.Errorf("declare evaluation queue: %w", err)
	}
	if err := channel.Qos(1, 0, false); err != nil {
		return fmt.Errorf("set worker prefetch: %w", err)
	}
	deliveries, err := channel.Consume(outbox.EvaluationQueue, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume evaluation queue: %w", err)
	}
	log.Print("worker consuming evaluation events")
	for {
		select {
		case <-ctx.Done():
			return nil
		case delivery, ok := <-deliveries:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return errors.New("RabbitMQ delivery stream closed")
			}
			if err := handleDelivery(ctx, delivery, evaluator); err != nil {
				return err
			}
		}
	}
}

func handleDelivery(ctx context.Context, delivery amqp.Delivery, evaluator RunEvaluator) error {
	event, err := decodeEvent(delivery.Body)
	if err != nil {
		log.Printf("discard invalid evaluation event %q: %v", delivery.MessageId, err)
		return delivery.Reject(false)
	}
	for ctx.Err() == nil {
		err := evaluator.Evaluate(ctx, event.RunID)
		if err == nil || errors.Is(err, ErrRunFinished) {
			return delivery.Ack(false)
		}
		if errors.Is(err, ErrRunNotFound) {
			log.Printf("discard event for missing run %s", event.RunID)
			return delivery.Reject(false)
		}
		log.Printf("evaluation run %s will retry: %v", event.RunID, err)
		if !pause(ctx, 2*time.Second) {
			return nil
		}
	}
	return nil
}

func decodeEvent(body []byte) (evaluationEvent, error) {
	if len(body) == 0 || len(body) > 4096 {
		return evaluationEvent{}, errors.New("invalid event size")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var event evaluationEvent
	if err := decoder.Decode(&event); err != nil {
		return evaluationEvent{}, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return evaluationEvent{}, errors.New("event must contain one object")
	}
	if event.SchemaVersion != 1 || !eventRunID.MatchString(event.RunID) {
		return evaluationEvent{}, errors.New("unsupported evaluation event")
	}
	return event, nil
}

func pause(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
