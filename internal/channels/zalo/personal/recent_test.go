package personal

import (
	"context"
	"strings"
	"testing"
)

// History comes back newest first, with cards as objects. The agent must get
// it oldest first, with every card's phone readable.
func TestGroupHistoryReadsCardsAndKeepsOrder(t *testing.T) {
	raw := []byte(`{"groupMsgs":[
	  {"type":1,"isSelf":false,"data":{"msgId":"3","uidFrom":"u1","dName":"Minh Pháp","ts":"1795413480000","msgType":"webchat","content":"Giao văn vỹ"}},
	  {"type":1,"isSelf":false,"data":{"msgId":"2","uidFrom":"u1","dName":"Minh Pháp","ts":"1795413470000","msgType":"chat.recommended","content":{"title":"Hoang Vung","description":"0384581944","action":"recommened.user","params":"999"}}},
	  {"type":1,"isSelf":true,"data":{"msgId":"1","uidFrom":"0","dName":"","ts":"1795413460000","msgType":"webchat","content":"Dạ em đây"}}
	]}`)
	c := &Channel{}
	got, err := c.renderHistory(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Text != "Dạ em đây" || got[2].Text != "Giao văn vỹ" {
		t.Fatalf("order or content wrong: %+v", got)
	}
	if !strings.Contains(got[1].Text, "Hoang Vung · SĐT 0384581944") || got[1].Sender != "Minh Pháp" {
		t.Fatalf("card not read: %+v", got[1])
	}
	if got[0].Sender != "Khởi Tâm (bot)" {
		t.Fatalf("the bot's own message should be marked: %+v", got[0])
	}
}
