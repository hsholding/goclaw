package protocol

import (
	"errors"
	"fmt"
)

// APIError is a non-zero error_code returned by a Zalo endpoint, either in
// the outer response envelope or in the decrypted inner one.
type APIError struct {
	Op      string // short operation label, e.g. "send message"
	Code    int
	Message string // Zalo's error_message, may be empty
}

func (e *APIError) Error() string {
	meaning := ErrorMeaning(e.Code)
	switch {
	case e.Message != "" && meaning != "":
		return fmt.Sprintf("zalo_personal: %s error code %d: %s (%s)", e.Op, e.Code, e.Message, meaning)
	case e.Message != "":
		return fmt.Sprintf("zalo_personal: %s error code %d: %s", e.Op, e.Code, e.Message)
	case meaning != "":
		return fmt.Sprintf("zalo_personal: %s error code %d (%s)", e.Op, e.Code, meaning)
	default:
		return fmt.Sprintf("zalo_personal: %s error code %d", e.Op, e.Code)
	}
}

// ErrorCode extracts the Zalo error code from err, or 0 if err is not an APIError.
func ErrorCode(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return 0
}

// Zalo error codes observed in production use of the zca-js fork (Ant CRM).
const (
	ErrCodeRefMsgNotReady    = 112 // referenced message not ready yet (undo/forward right after send)
	ErrCodeInvalidParams     = 114
	ErrCodeRecipientOptOut   = 119 // recipient turned off receiving messages
	ErrCodeStrangerPenalty   = 120 // account penalised for messaging too many strangers
	ErrCodeStrangerBlocked   = 122 // recipient blocks messages from strangers
	ErrCodeSendTooFast       = 127 // sent too fast — message was NOT delivered
	ErrCodeNotGroupMember    = 164
	ErrCodeNoPermission      = 166
	ErrCodeRateLimited       = 221 // too many requests on this account
	ErrCodeWaitingApproval   = 240 // join request pending admin approval
	ErrCodeDailyQuotaReached = 301
)

var errorMeanings = map[int]string{
	ErrCodeRefMsgNotReady:    "referenced message not ready yet",
	ErrCodeInvalidParams:     "invalid parameters for this context",
	ErrCodeRecipientOptOut:   "recipient does not accept messages",
	ErrCodeStrangerPenalty:   "account penalised for messaging too many strangers",
	ErrCodeStrangerBlocked:   "recipient blocks messages from strangers",
	ErrCodeSendTooFast:       "sent too fast, message not delivered",
	ErrCodeNotGroupMember:    "not a member of this group",
	ErrCodeNoPermission:      "missing permission",
	170:                      "no longer in the pending list",
	178:                      "already a group member",
	215:                      "recipient blocks friend requests",
	ErrCodeRateLimited:       "too many requests, account throttled",
	224:                      "friend list is full",
	225:                      "already friends",
	ErrCodeWaitingApproval:   "waiting for group admin approval",
	ErrCodeDailyQuotaReached: "daily quota reached",
}

// ErrorMeaning returns a short English description of a known Zalo error code, or "".
func ErrorMeaning(code int) string { return errorMeanings[code] }

// IsNotDelivered reports whether err means Zalo confirmed the message did not
// reach the recipient, so resending cannot create a duplicate. Timeouts and
// unknown errors are NOT included: the message may have been delivered.
func IsNotDelivered(err error) bool {
	return ErrorCode(err) == ErrCodeSendTooFast
}

// IsThrottled reports whether err is Zalo asking the account to slow down.
func IsThrottled(err error) bool {
	c := ErrorCode(err)
	return c == ErrCodeSendTooFast || c == ErrCodeRateLimited
}
