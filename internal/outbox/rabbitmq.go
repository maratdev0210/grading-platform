package outbox

import (
	"context"
	"errors"
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"
)

const EvaluationQueue = "grading.evaluate"

type RabbitPublisher struct {
	connection *amqp.Connection
	channel    *amqp.Channel
	returns    <-chan amqp.Return
	queue      string
}

func NewRabbitPublisher(url string) (*RabbitPublisher, error) {
	return newRabbitPublisher(url, EvaluationQueue)
}

func newRabbitPublisher(url, queue string) (*RabbitPublisher, error) {
	connection, err := amqp.Dial(url)
	if err != nil {
		return nil, fmt.Errorf("connect to RabbitMQ: %w", err)
	}
	channel, err := connection.Channel()
	if err != nil {
		connection.Close()
		return nil, fmt.Errorf("open RabbitMQ channel: %w", err)
	}
	if _, err := channel.QueueDeclare(queue, true, false, false, false,
		amqp.Table{"x-queue-type": "quorum"}); err != nil {
		channel.Close()
		connection.Close()
		return nil, fmt.Errorf("declare evaluation queue: %w", err)
	}
	if err := channel.Confirm(false); err != nil {
		channel.Close()
		connection.Close()
		return nil, fmt.Errorf("enable publisher confirms: %w", err)
	}
	returns := channel.NotifyReturn(make(chan amqp.Return, 1))
	return &RabbitPublisher{connection: connection, channel: channel, returns: returns, queue: queue}, nil
}

func (p *RabbitPublisher) Publish(ctx context.Context, eventID string, payload []byte) error {
	confirm, err := p.channel.PublishWithDeferredConfirmWithContext(ctx, "", p.queue, true, false,
		amqp.Publishing{
			ContentType: "application/json", DeliveryMode: amqp.Persistent,
			MessageId: eventID, Body: payload,
		})
	if err != nil {
		return fmt.Errorf("send evaluation event: %w", err)
	}
	if confirm == nil {
		return errors.New("publisher confirm was not created")
	}
	acked, err := confirm.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("wait for publisher confirm: %w", err)
	}
	select {
	case returned := <-p.returns:
		return fmt.Errorf("evaluation event was returned: %s", returned.ReplyText)
	default:
	}
	if !acked {
		return errors.New("RabbitMQ rejected evaluation event")
	}
	return nil
}

func (p *RabbitPublisher) Close() error {
	channelErr := p.channel.Close()
	connectionErr := p.connection.Close()
	return errors.Join(channelErr, connectionErr)
}
