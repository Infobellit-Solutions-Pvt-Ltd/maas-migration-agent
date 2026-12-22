package notify

import (
	"context"
	"errors"
	"time"
)

// DeliveryErrorClass classifies provider failures for retry vs dead-letter.
type DeliveryErrorClass int

const (
	DeliveryOK DeliveryErrorClass = iota
	DeliveryTransient
	DeliveryPermanent
)

// DeliveryError wraps a provider failure with classification and optional Retry-After.
type DeliveryError struct {
	Class      DeliveryErrorClass
	Message    string
	RetryAfter time.Duration
	StatusCode int
}

func (e *DeliveryError) Error() string {
	if e == nil {
		return "delivery error"
	}
	return e.Message
}

// WorkflowAcceptedAck is returned when the Workflows endpoint accepted the request.
type WorkflowAcceptedAck struct {
	StatusCode int
	AcceptedAt time.Time
}

// Provider sends a formatted notification payload to an external channel.
type Provider interface {
	Send(ctx context.Context, formatted []byte) (WorkflowAcceptedAck, error)
}

// ClassifyError maps an error to a delivery class.
func ClassifyError(err error) DeliveryErrorClass {
	if err == nil {
		return DeliveryOK
	}
	var de *DeliveryError
	if errors.As(err, &de) {
		return de.Class
	}
	return DeliveryTransient
}
