package personal

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// Zalo answers to a friend request that are not failures.
const (
	friendReqAlreadyFriends = 225 // the two are already friends
	friendReqTheyAsked      = 222 // they had asked first; this request accepts theirs
)

// SendFriendRequest asks userID to become a friend of this bot account, with
// message shown on the request.
//
// It matters for a bot that writes first: Zalo files a message from somebody
// who is not a friend under "messages from strangers", where it is easy to
// miss, while a friend request raises a notification of its own.
func (c *Channel) SendFriendRequest(ctx context.Context, userID, message string) (channels.FriendRequestResult, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", fmt.Errorf("zalo_personal: friend request needs a user id")
	}
	if c.isOffline() {
		// The evaluation copy reaches nobody: keep the request where the
		// replies are kept, so a test can see it was made.
		if err := c.sendOffline(ctx, bus.OutboundMessage{ChatID: userID, Content: "[friend request] " + message}); err != nil {
			return "", err
		}
		return channels.FriendRequestSent, nil
	}
	api := c.API()
	if api == nil {
		return "", fmt.Errorf("zalo_personal: not connected")
	}
	if err := c.sendLimiter.Wait(ctx); err != nil {
		return "", err
	}
	_, err := api.SendFriendRequest(ctx, protocol.SendFriendRequestParams{UserID: userID, Msg: message})
	if err == nil {
		return channels.FriendRequestSent, nil
	}
	var apiErr *protocol.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case friendReqAlreadyFriends:
			return channels.FriendRequestAlreadyFriends, nil
		case friendReqTheyAsked:
			return channels.FriendRequestAccepted, nil
		}
	}
	return "", err
}
