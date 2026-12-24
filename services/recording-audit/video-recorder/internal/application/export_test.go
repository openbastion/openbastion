package application

import "context"

// ReadVideoAuthorsScanning is ReadVideoAuthors with a small bound on the inputs a page reads.
func (s *RecorderService) ReadVideoAuthorsScanning(ctx context.Context, actorID string, roles []string, sessionID, cursor string, limit, maxScan int) (VideoAuthorPage, error) {
	return s.readVideoAuthors(ctx, actorID, roles, sessionID, cursor, limit, maxScan)
}
