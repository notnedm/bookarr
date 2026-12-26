package store

import (
	"context"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// CreateNotification inserts n for the user and sets its ID and CreatedAt.
func (s *Store) CreateNotification(ctx context.Context, userID int64, n *model.NotificationDTO) error {
	stamp(&n.CreatedAt)
	id, err := insert(ctx, s.DB, `INSERT INTO notifications(user_id, type, title, body, link, read, created_at)
		VALUES(?,?,?,?,?,?,?)`,
		userID, n.Type, n.Title, n.Body, n.Link, n.Read, formatTime(n.CreatedAt))
	n.ID = id
	return err
}

// ListNotifications returns one page of a user's notifications, newest first,
// and the total count.
func (s *Store) ListNotifications(ctx context.Context, userID int64, limit, offset int) ([]model.NotificationDTO, int, error) {
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id = ?`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := queryAll(ctx, s.DB, func(r scanner, n *model.NotificationDTO) error {
		return r.Scan(&n.ID, &n.Type, &n.Title, &n.Body, &n.Link, &n.Read, timeCol{&n.CreatedAt})
	}, `SELECT id, type, title, body, link, read, created_at FROM notifications
		WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?`, userID, limit, offset)
	return rows, total, err
}

// UnreadNotifications counts a user's unread notifications.
func (s *Store) UnreadNotifications(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id = ? AND read = 0`, userID).Scan(&n)
	return n, err
}

// MarkNotificationsRead marks the user's notifications with ids, or all of
// them, as read. Ids of other users are ignored.
func (s *Store) MarkNotificationsRead(ctx context.Context, userID int64, ids []int64, all bool) error {
	list, err := idList(ids)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE notifications SET read = 1
		WHERE user_id = ? AND read = 0 AND (? OR id IN (SELECT value FROM json_each(?)))`, userID, all, list)
	return err
}

// HasNotification reports whether the user got this notification since the
// given time.
func (s *Store) HasNotification(ctx context.Context, userID int64, n model.NotificationDTO, since time.Time) (bool, error) {
	var found bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM notifications
		WHERE user_id = ? AND type = ? AND link = ? AND body = ? AND created_at >= ?)`,
		userID, n.Type, n.Link, n.Body, formatTime(since)).Scan(&found)
	return found, err
}

// PurgeNotifications deletes notifications created before olderThan.
func (s *Store) PurgeNotifications(ctx context.Context, olderThan time.Time) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM notifications WHERE created_at < ?`, formatTime(olderThan))
	return err
}
