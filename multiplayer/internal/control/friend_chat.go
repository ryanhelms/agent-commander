package control

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// FriendChatSource marks a claim authorized by current relay friendship.
const FriendChatSource = "@chat-friends"

func (s *Service) changeFriendChat(ctx context.Context, p Principal, r *http.Request) (any, error) {
	resource := r.PathValue("resource")
	if resource != fmt.Sprintf("chat-%x", sha256.Sum256([]byte(p.User+"\x00"+p.Device))) {
		return nil, forbidden()
	}
	enable := r.Method == http.MethodPut
	err := s.write(ctx, func(tx pgx.Tx) error {
		if err := s.requireDevice(ctx, tx, p); err != nil {
			return err
		}
		if enable {
			tag, err := tx.Exec(ctx, `INSERT INTO mp_friend_chat(resource)
				SELECT id FROM mp_resources WHERE id=$1 AND owner_id=$2 AND device=$3
				  AND kind='agent' AND workspace_id='' AND NOT coordinator_inbox_ended
				  AND actions @> ARRAY['chat.message','chat.file']::text[]
				ON CONFLICT(resource) DO UPDATE SET resource=EXCLUDED.resource`, resource, p.User, p.Device)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return forbidden()
			}
			return nil
		}
		if _, err := tx.Exec(ctx, "DELETE FROM mp_friend_chat WHERE resource=$1", resource); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, denyUnavailableChildren+" AND c.resource=$1", resource)
		return err
	})
	return map[string]bool{"enabled": enable}, err
}
