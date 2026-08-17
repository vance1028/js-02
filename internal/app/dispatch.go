package app

import (
	"dispatch.ejinabanner/internal/domain"
)

// recordDispatch persists a new dispatch message.
func (s *Service) recordDispatch(kind domain.DispatchKind, targetID, key, payload string) domain.DispatchMessage {
	now := s.Clock.Now()
	msg := domain.DispatchMessage{
		ID:             domain.NewID("disp"),
		Kind:           kind,
		TargetID:       targetID,
		IdempotencyKey: key,
		Status:         domain.DispatchSent,
		Payload:        payload,
		CreatedAt:      now,
		SentCount:      1,
		LastSentAt:     &now,
	}
	s.Store.PutDispatch(msg)
	return msg
}

// findDispatch looks up a dispatch message by kind, target and idempotency key.
func (s *Service) findDispatch(kind domain.DispatchKind, targetID, key string) (domain.DispatchMessage, bool) {
	for _, m := range s.Store.ListDispatches() {
		if m.Kind == kind && m.TargetID == targetID && m.IdempotencyKey == key {
			return m, true
		}
	}
	return domain.DispatchMessage{}, false
}
