package window

import (
	"bufio"
	"encoding/json"
	"net"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
)

// AnswerApprove is the window's end of the approve link: each question goes in
// the window's bar, and what was chosen goes back under its id. The loop goes
// on reading while a question waits, because what it is waiting to read is the
// word that somebody else has answered. A link that closes takes its questions
// with it.
func AnswerApprove(conn net.Conn) {
	defer conn.Close()
	defer theBar.withdrawAll()
	var writing sync.Mutex
	reader := bufio.NewReader(conn)
	for {
		kind, body, err := bridge.ReadMessage(reader)
		if err != nil {
			return
		}
		switch kind {
		case bridge.AskApprove:
			var ask bridge.ApproveAsk
			if json.Unmarshal(body, &ask) != nil {
				continue
			}
			// Put up here, before the next word is read, so a withdrawal right behind
			// it finds it.
			standing := theBar.Put(ask.ID, ask.Question, time.Duration(ask.WaitMS)*time.Millisecond)
			go func() {
				said := theBar.Wait(standing, nil)
				raw, err := json.Marshal(bridge.ApproveReply{ID: ask.ID, Choice: said})
				if err != nil {
					return
				}
				writing.Lock()
				defer writing.Unlock()
				bridge.WriteMessage(conn, bridge.ReplyOK, raw)
			}()
		case bridge.AskWithdraw:
			var gone bridge.ApproveWithdraw
			if json.Unmarshal(body, &gone) != nil {
				continue
			}
			theBar.Withdraw(gone.ID)
		}
	}
}
