package channels

import (
	"context"
	"fmt"
)

// FriendRequestResult says what became of a friend request.
type FriendRequestResult string

const (
	// FriendRequestSent: the request is waiting for the other person.
	FriendRequestSent FriendRequestResult = "sent"
	// FriendRequestAlreadyFriends: nothing to ask, the two are already friends.
	FriendRequestAlreadyFriends FriendRequestResult = "already_friends"
	// FriendRequestAccepted: the other person had already asked, and this
	// request counts as accepting theirs.
	FriendRequestAccepted FriendRequestResult = "accepted"
)

// FriendRequestProvider is implemented by channels whose accounts have a
// friend list a message can be held back by (Zalo personal: a message from
// somebody who is not a friend lands in a separate "strangers" folder).
type FriendRequestProvider interface {
	SendFriendRequest(ctx context.Context, userID, message string) (FriendRequestResult, error)
}

// SendFriendRequest delegates to the channel's FriendRequestProvider.
func (m *Manager) SendFriendRequest(ctx context.Context, channelName, userID, message string) (FriendRequestResult, error) {
	m.mu.RLock()
	ch, ok := m.channels[channelName]
	m.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("channel %q not found", channelName)
	}
	frp, ok := ch.(FriendRequestProvider)
	if !ok {
		return "", fmt.Errorf("channel %q cannot send friend requests", channelName)
	}
	return frp.SendFriendRequest(ctx, userID, message)
}
