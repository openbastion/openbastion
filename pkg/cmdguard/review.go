package cmdguard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
	"github.com/openbastion/openbastion/pkg/proxycore"
)

// The review of a command line (ADR-0228 § 8): the Enter stays here until the Session Broker says
// that another person approved the line. The Broker is given the ranks of the line in the recording,
// never the line, and what it answers is a status: nothing it says can become something to run.

// Review is what the Session Broker is told of a line under review.
type Review struct {
	ID            string // 128 bits, in hexadecimal
	SessionID     string
	Rule          int
	Program       string // of the rule
	PolicySHA256  string
	FirstSequence int64
	LastSequence  int64
}

// Reviewer is the Session Broker, for the reviews of one proxy.
type Reviewer interface {
	RequestCommandReview(ctx context.Context, review Review) error
	// ClaimCommandReview says where the review stands. It answers ReviewGranted once.
	ClaimCommandReview(ctx context.Context, reviewID, sessionID string) (status string, err error)
	CancelCommandReview(ctx context.Context, reviewID, sessionID, reason string) error
}

// ErrReviewRefused is an answer of the Session Broker that asking again would not change.
var ErrReviewRefused = errors.New("the command review is refused")

// What a claim answers, in the words of the Session Broker.
const (
	ReviewPending   = "pending"
	ReviewGranted   = "granted"
	ReviewRejected  = "rejected"
	ReviewExpired   = "expired"
	ReviewCancelled = "cancelled"
)

// Why the proxy gives a review up.
const (
	reviewAbandoned    = "operator_abandoned"
	reviewSessionEnded = "session_ended"
	reviewAnswerLost   = "answer_lost" // the Broker may have opened it, and did not say so
)

const (
	reviewPoll = time.Second
	// reviewLimit is when the proxy stops asking: the five minutes of the Session Broker, which ends
	// the review by itself, and a margin for its answer.
	reviewLimit       = 5*time.Minute + 10*time.Second
	reviewCallTimeout = 5 * time.Second
	maxReviewedLines  = 64
)

// heldLine is a line that waits for its review.
type heldLine struct {
	review      Review
	text        string // the line
	keys        []byte // what is left to send, the Enter included
	inConstruct bool
	begun       time.Time     // when the first part of it was sent; zero if none was
	over        chan struct{} // closed once the line is given up; ended says why
	ended       string
}

// recordedBlock is the text a review is about: a line, or the lines of a construct.
type recordedBlock struct {
	first, last int64
	lines       int
	exact       bool // the recording shows what the shell reads
}

func (b *recordedBlock) add(line proxycore.SubmittedLine, continued bool) {
	if !continued {
		*b = recordedBlock{first: line.Sequence, exact: true}
	}
	b.lines++
	b.exact = b.exact && line.Sequence > 0 && !line.Unfollowed && !line.Truncated && printable(line.Text) &&
		// The recording drops the blanks around a line. They mean nothing to a command, but may to a
		// text that a construct quotes, or after a backslash.
		(line.Text == line.Recorded || !continued && strings.Trim(line.Text, " ") == line.Recorded && !strings.HasSuffix(line.Recorded, `\`))
	if b.lines > 1 && line.Sequence != b.last+1 {
		b.exact = false
	}
	b.last = line.Sequence
}

// printable: no character of the text may hide another one, or be replaced, before who reads it.
func printable(text string) bool {
	for _, r := range text {
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return false
		}
	}
	return true
}

// reviewOf is the review a line waits for, or why nobody could decide of it.
func (g *Guard) reviewOf(v judge.Verdict, line proxycore.SubmittedLine) (refusal string, review *Review) {
	details := g.ruleDetails(v)
	refused := func(reason, why string) (string, *Review) {
		details["reason"] = reason
		g.auditRefusal(details)
		return fmt.Sprintf("rule %d of the account's command policy wants another person to approve this command, and %s", v.Rule, why), nil
	}
	switch {
	case line.Secret:
		return refused("review_at_secret_prompt", "what is typed at a prompt for a secret is not shown to anyone")
	case !g.block.exact:
		return refused("review_not_shown", "the recording would not show it as it runs: use printable characters, no blank line and no indentation in a construct")
	case g.block.lines > maxReviewedLines:
		return refused("review_not_shown", fmt.Sprintf("it is longer than %d lines", maxReviewedLines))
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return refused("review_unavailable", "the review could not be asked for")
	}
	return "", &Review{ID: hex.EncodeToString(id[:]), SessionID: g.sessionID, Rule: v.Rule, Program: details["program"], PolicySHA256: g.digest,
		FirstSequence: g.block.first, LastSequence: g.block.last}
}

// hold keeps the line and asks for its review, away from the operator's input: Ctrl-C must be read
// meanwhile, and what the target shows keeps coming.
func (g *Guard) hold(h *heldLine, target io.Writer) {
	h.over = make(chan struct{})
	previous, done := g.last, make(chan struct{})
	g.held, g.last, g.lastInput = h, done, g.now()
	_, _ = fmt.Fprintf(g.operator, "\r\nopenbastion: rule %d of the account's command policy wants another person to approve this command. "+
		"Waiting, 5 minutes at most; Ctrl-C gives it up.\r\n", h.review.Rule)
	go func() {
		defer close(done)
		if previous != nil {
			<-previous // a session has one review at a time
		}
		g.await(h, target)
	}()
}

// whileHeld reads what the operator types while a line waits: Ctrl-C, and nothing else.
func (g *Guard) whileHeld(p []byte, target io.Writer) error {
	if len(p) > 0 {
		g.lastInput = g.now()
	}
	if bytes.IndexByte(p, ctrlC) < 0 {
		return nil
	}
	return g.giveUp(reviewAbandoned, target)
}

// giveUp ends the wait. The line does not run, whatever is decided of it from now on.
func (g *Guard) giveUp(reason string, target io.Writer) error {
	h := g.held
	g.held, h.ended = nil, reason
	close(h.over)
	return g.notRun(h, "review_abandoned", "you gave it up before it was approved", target)
}

// stop is called when the session is over: a line that waits never runs.
func (g *Guard) stop() {
	g.lock.Lock()
	defer g.lock.Unlock()
	g.endHeld()
}

func (g *Guard) endHeld() {
	if h := g.held; h != nil {
		g.held, h.ended = nil, reviewSessionEnded
		close(h.over)
		g.auditRefusal(g.reviewDetails(h, "review_session_ended"))
		ctx, cancel := context.WithTimeout(context.WithoutCancel(g.ctx), commandAuditTimeout)
		defer cancel()
		if err := g.lines.RecordEvent(ctx, notRunMark("the session ended before it was approved")); err != nil {
			log.Printf("command-guard: session %s: the recording does not say that a command under review was not run: %v", g.sessionID, err)
		}
	}
}

// await asks for the review, then where it stands, until it is over.
func (g *Guard) await(h *heldLine, target io.Writer) {
	base := context.WithoutCancel(g.ctx) // a review is given up even when the session is cut
	call := func(do func(context.Context) error) error {
		ctx, cancel := context.WithTimeout(base, reviewCallTimeout)
		defer cancel()
		return do(ctx)
	}
	cancelReview := func(reason string) {
		for attempt := 1; ; attempt++ {
			err := call(func(ctx context.Context) error {
				return g.policy.Reviews.CancelCommandReview(ctx, h.review.ID, h.review.SessionID, reason)
			})
			// After a lost answer, a review that is not found may be about to be opened.
			if err == nil || errors.Is(err, ErrReviewRefused) && reason != reviewAnswerLost {
				return
			}
			if attempt == 3 {
				log.Printf("command-guard: session %s: the command review %s was not given up, it ends by itself: %v", g.sessionID, h.review.ID, err)
				return
			}
			time.Sleep(g.reviewEvery)
		}
	}
	if err := call(func(ctx context.Context) error { return g.policy.Reviews.RequestCommandReview(ctx, h.review) }); err != nil {
		log.Printf("command-guard: session %s: the review of a command was not opened: %v", g.sessionID, err)
		g.settle(h, "review_unavailable", "its review could not be asked for", target)
		if !errors.Is(err, ErrReviewRefused) {
			cancelReview(reviewAnswerLost)
		}
		return
	}
	limit := time.NewTimer(g.reviewFor)
	defer limit.Stop()
	tick := time.NewTicker(g.reviewEvery)
	defer tick.Stop()
	for {
		select {
		case <-h.over:
			cancelReview(h.ended)
			return
		case <-limit.C:
			g.settle(h, "review_expired", "nobody approved it in time", target)
			return
		case <-tick.C:
		}
		select {
		case <-h.over: // both were ready: an approval must not be used for a line that is given up
			cancelReview(h.ended)
			return
		default:
		}
		var status string
		err := call(func(ctx context.Context) (err error) {
			status, err = g.policy.Reviews.ClaimCommandReview(ctx, h.review.ID, h.review.SessionID)
			return err
		})
		switch {
		case errors.Is(err, ErrReviewRefused):
			log.Printf("command-guard: session %s: the command review %s cannot be claimed: %v", g.sessionID, h.review.ID, err)
			g.settle(h, "review_unavailable", "its review could not be read", target)
			return
		case err != nil || status == ReviewPending:
			continue
		case status == ReviewGranted:
			g.release(h, target)
			return
		case status == ReviewRejected:
			g.settle(h, "review_rejected", "it was rejected", target)
			return
		case status == ReviewExpired:
			g.settle(h, "review_expired", "nobody approved it in time", target)
			return
		default:
			g.settle(h, "review_cancelled", "its review was cancelled", target)
			return
		}
	}
}

// release sends an approved line, unless it was given up or the session is cut.
func (g *Guard) release(h *heldLine, target io.Writer) {
	g.lock.Lock()
	defer g.lock.Unlock()
	if g.held != h || g.ctx.Err() != nil {
		return
	}
	g.held = nil
	g.dropping = true // the rest of a paste that is still coming
	_, _ = io.WriteString(g.operator, "\r\nopenbastion: approved.\r\n")
	keys := h.keys
	g.sizing.Lock()
	defer g.sizing.Unlock()
	if g.lost(h.begun) {
		keys = g.retyped(h.text, h.keys[len(h.keys)-1])
	}
	if err := g.send(keys, target); err != nil {
		log.Printf("command-guard: session %s: an approved command did not reach the target: %v", g.sessionID, err)
	}
	g.shield, g.enteredAt = false, g.now()
}

// settle ends the wait of a line that is not approved.
func (g *Guard) settle(h *heldLine, reason, why string, target io.Writer) {
	g.lock.Lock()
	defer g.lock.Unlock()
	if g.held != h {
		return
	}
	g.held = nil
	if err := g.notRun(h, reason, why, target); err != nil {
		log.Printf("command-guard: session %s: a refused command could not be erased at the target, or marked in the recording: %v", g.sessionID, err)
	}
}

func (g *Guard) notRun(h *heldLine, reason, why string, target io.Writer) error {
	// Erased first: the audit may take its time, and the line does not run whether it answers or not.
	err := g.refuse(fmt.Sprintf("rule %d of the account's command policy wants another person to approve this command, and %s", h.review.Rule, why), h.inConstruct, !h.begun.IsZero(), target)
	g.auditRefusal(g.reviewDetails(h, reason))
	return err
}

func (g *Guard) reviewDetails(h *heldLine, reason string) map[string]string {
	return map[string]string{"rule": fmt.Sprint(h.review.Rule), "program": h.review.Program, "reason": reason, "review_id": h.review.ID}
}
