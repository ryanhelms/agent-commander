package control

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	chatMessageAction = "chat.message"
	chatFileAction    = "chat.file"
	chatLeaseWindow   = 24 * time.Hour
	chatRenewBefore   = time.Hour
	ChatMessageUses   = 1000
	ChatFileUses      = 1_000_000
)

var chatPairingID = regexp.MustCompile("^[a-z0-9]{32,64}$")

type ChatPairingWindow struct {
	StartsAt  time.Time `json:"startsAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func newChatPairingPolicy(pairingID string, window ChatPairingWindow) grantPolicy {
	return grantPolicy{chatPairing: pairingID, ExpiresAt: window.ExpiresAt, Limits: []Limit{
		{Action: chatMessageAction, ExpiresAt: window.ExpiresAt, MaxUses: ChatMessageUses, Approval: "auto", Attribution: "owner"},
		{Action: chatFileAction, ExpiresAt: window.ExpiresAt, MaxUses: ChatFileUses, Approval: "auto", Attribution: "owner"},
	}}
}

func (s *Service) changeChatPairing(ctx context.Context, p Principal, r *http.Request) (any, error) {
	var in struct {
		PairingID string `json:"pairingId"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	res, handle := r.PathValue("resource"), strings.ToLower(r.PathValue("handle"))
	if !strings.HasPrefix(res, "chat-") || !chatPairingID.MatchString(in.PairingID) {
		return nil, bad("provide an AC Chat inbox and pairing ID")
	}
	var window ChatPairingWindow
	var revoked bool
	err := s.write(ctx, func(tx pgx.Tx) error {
		if err := s.requireDevice(ctx, tx, p); err != nil {
			return err
		}
		var caps []string
		if err := tx.QueryRow(ctx, `SELECT actions FROM mp_resources WHERE id=$1 AND owner_id=$2 AND device=$3
			AND kind='agent' AND NOT coordinator_inbox_ended FOR UPDATE`, res, p.User, p.Device).Scan(&caps); err != nil {
			return missingRow(err, "no owned AC Chat inbox")
		}
		var peer string
		if err := tx.QueryRow(ctx, "SELECT user_id FROM mp_profiles WHERE handle=$1", handle).Scan(&peer); err != nil {
			return missingRow(err, "no paired user")
		}
		if r.Method != http.MethodDelete {
			if !slices.Contains(caps, chatMessageAction) || !slices.Contains(caps, chatFileAction) {
				return bad("the inbox must offer both AC Chat actions")
			}
			if err := requireFriend(ctx, tx, p.User, peer, handle); err != nil {
				return err
			}
		}
		var existingID string
		var expiry, now time.Time
		err := tx.QueryRow(ctx, `SELECT chat_pairing,expires_at,statement_timestamp() FROM mp_grants
			WHERE resource=$1 AND grantee=$2 AND source='' FOR UPDATE`, res, peer).Scan(&existingID, &expiry, &now)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if r.Method == http.MethodDelete {
			revoked = existingID == in.PairingID
			if !revoked {
				return nil // An old stop cannot remove a replacement pairing.
			}
			return revokeGrant(ctx, tx, res, peer, p.User, "")
		}
		if r.Method == http.MethodPut && existingID != in.PairingID {
			start := time.Now().UTC().Truncate(time.Microsecond)
			window = ChatPairingWindow{StartsAt: start, ExpiresAt: start.Add(chatLeaseWindow)}
			policy := newChatPairingPolicy(in.PairingID, window)
			if err := policy.validate(start); err != nil {
				return err
			}
			if err := checkGrantPolicy(ctx, tx, policy); err != nil {
				return err
			}
			return policy.apply(ctx, tx, res, peer, p.User, "")
		}
		if existingID != in.PairingID {
			return missingRow(pgx.ErrNoRows, "AC Chat pairing was revoked or replaced")
		}
		window = ChatPairingWindow{StartsAt: expiry.Add(-chatLeaseWindow), ExpiresAt: expiry}
		if expiry.After(now.Add(chatRenewBefore)) {
			return nil
		}
		if err := denyUnavailableForGrant(ctx, tx, res, peer); err != nil {
			return err
		}
		window = ChatPairingWindow{StartsAt: now, ExpiresAt: now.Add(chatLeaseWindow)}
		if err := checkGrantPolicy(ctx, tx, newChatPairingPolicy(in.PairingID, window)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mp_grant_limits SET expires_at=$3,used=0
			WHERE resource=$1 AND grantee=$2 AND source=''`, res, peer, window.ExpiresAt); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE mp_grants SET expires_at=$3,used=0
			WHERE resource=$1 AND grantee=$2 AND source=''`, res, peer, window.ExpiresAt)
		return err
	})
	if err != nil {
		return nil, err
	}
	if r.Method == http.MethodDelete {
		return map[string]bool{"revoked": revoked}, nil
	}
	return window, nil
}
