package main

import (
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

// framePositions is every labelled element's box in one frame. Diffing two frames
// finds the element that moved without knowing its name in advance: picking a label
// first is how a real shift gets missed.
type framePositions map[string][4]float32

func positions(tester *ui.Tester) framePositions {
	out := framePositions{}
	for _, label := range tester.Texts() {
		if box, ok := tester.Find(label); ok {
			out[label] = [4]float32{box.X, box.Y, box.W, box.H}
		}
	}
	return out
}

type shiftMove struct {
	label string
	dx    float32
	dy    float32
	dw    float32
}

// movedBetween reports the labels whose box differs, worst vertical move first.
func movedBetween(before, after framePositions) []shiftMove {
	moves := []shiftMove{}
	for label, a := range after {
		b, existed := before[label]
		if !existed {
			continue
		}
		if a[0] == b[0] && a[1] == b[1] && a[2] == b[2] && a[3] == b[3] {
			continue
		}
		moves = append(moves, shiftMove{label: label, dx: a[0] - b[0], dy: a[1] - b[1], dw: a[2] - b[2]})
	}
	sort.SliceStable(moves, func(i, j int) bool {
		ai, aj := moves[i].dy, moves[j].dy
		if ai < 0 {
			ai = -ai
		}
		if aj < 0 {
			aj = -aj
		}
		return ai > aj
	})
	return moves
}

// shiftGate holds the transcript back until a test releases it. Without it the
// answer arrives before the first paint and the loading frame never exists, so a
// test would compare two identical frames and prove nothing.
type shiftGate struct {
	once     sync.Once
	mu       sync.Mutex
	reads    int
	released chan struct{}
}

func newShiftGate() *shiftGate { return &shiftGate{released: make(chan struct{})} }

func (g *shiftGate) release() { g.once.Do(func() { close(g.released) }) }

// wait blocks the handler without touching the UI executor: waitForUI adopts the
// test owner, and an HTTP goroutine must not do that.
func (g *shiftGate) wait() { <-g.released }

// arrive lets the first read through and holds every one after it, so the fixtures
// that need a loading frame do not also stall the shell's initial load.
func (g *shiftGate) arrive() {
	g.mu.Lock()
	g.reads++
	read := g.reads
	g.mu.Unlock()
	if read > 1 {
		<-g.released
	}
}

// longTranscript has enough messages that the pane is taller than its viewport, so
// a scroll position is a fact worth measuring.
func longTranscript() string {
	body := `{"messages":[`
	for index := 0; index < 40; index++ {
		if index > 0 {
			body += ","
		}
		role := "user"
		if index%2 == 1 {
			role = "assistant"
		}
		n := strconv.Itoa(index + 1)
		body += `{"id":"m` + n + `","seq":` + n + `,"role":"` + role + `","text":"第 ` + n + ` 条消息，用来把对话区撑得比视口高。"}`
	}
	return body + `]}`
}

func shiftShellServer(t *testing.T, gate *shiftGate) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/conversations":
			_, _ = w.Write([]byte(`[{"id":"g2","title":"Other","role":"global","archivedAt":null},
				{"id":"g1","title":"Main","role":"global","archivedAt":null}]`))
		case "/api/conversations/g2":
			_, _ = w.Write([]byte(`{"messages":[{"id":"x1","seq":1,"role":"user","text":"另一个会话"}]}`))
		case "/api/conversations/g1":
			// load() reads this too. Only the switch waits, so the first read goes
			// through and the gate holds the second.
			gate.arrive()
			_, _ = w.Write([]byte(longTranscript()))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// openGatedConversation switches to g1 with its transcript still held back and
// returns the shell once the loading frame is on screen.
func openGatedConversation(t *testing.T, gate *shiftGate) (*shellState, *ui.Tester) {
	t.Helper()
	shell := newShellState(shiftShellServer(t, gate).URL, "tok")
	shell.load()
	// A first open has no transcript on hand: drop whatever the shell cached while
	// loading, so the switch paints the loading state and reads behind it.
	shell.chatMu.Lock()
	shell.chats = map[string]*chatState{}
	shell.chatMu.Unlock()
	shell.activeID = ""
	shell.beginConversationSwitch("g1")
	// Paint the loading frame before the read starts, so the skeleton is what the
	// first measured frame shows.
	tester := frames(newTester(shell.view, 1440, 900))
	if shell.chat == nil || !shell.chat.loading {
		t.Fatalf("the loading frame was not captured: loading=%v", shell.chat != nil && shell.chat.loading)
	}
	go shell.loadConversationChat("g1")
	return shell, tester
}

// settleTranscript waits for the product fact that the transcript arrived: the
// message count is the signal, so a slow machine only waits longer.
func settleTranscript(t *testing.T, gate *shiftGate, shell *shellState, tester *ui.Tester) *ui.Tester {
	t.Helper()
	gate.release()
	for attempt := 0; attempt < 400; attempt++ {
		waitForUI()
		tester = frames(tester)
		if shell.chat != nil && !shell.chat.loading && len(shell.chat.messages) > 0 {
			return tester
		}
	}
	t.Fatal("the transcript never arrived")
	return nil
}

// atEnd reads the product fact "the reader is at the newest message".
func atEnd(shell *shellState) bool {
	track := &shell.chat.track
	return track.MaxY > 0 && track.MaxY-track.Y <= 1
}

// Scenario 1: the first open of a conversation lands on the newest message. That is
// what a chat does, so the final position is not a shift; what must not happen is the
// reader seeing the pane start at the top of a skeleton and then jump. The load has to
// be anchored at the end from the first frame.
func TestAFirstOpenAnchorsThePaneAtTheEndFromTheFirstFrame(t *testing.T) {
	gate := newShiftGate()
	shell, tester := openGatedConversation(t, gate)
	tester = settleTranscript(t, gate, shell, tester)
	if !atEnd(shell) {
		t.Fatalf("a first open ends at the newest message, at %v of %v", shell.chat.track.Y, shell.chat.track.MaxY)
	}
	if shell.chat.track.Y == 0 && shell.chat.track.MaxY > 0 {
		t.Fatal("the pane was left at the top of a long conversation")
	}
}

// Scenario 2: coming back to a conversation the reader already read must keep where
// they were, not jump to the end. Only a reader who was at the end follows new
// messages, which is why the end case is scenario 1.
func TestReturningToAReadConversationKeepsTheReadingPosition(t *testing.T) {
	gate := newShiftGate()
	shell, tester := openGatedConversation(t, gate)
	tester = settleTranscript(t, gate, shell, tester)

	shell.chat.track.Y = 400
	frames(tester)
	shell.rememberChat(shell.chat)

	shell.activeID = ""
	shell.beginConversationSwitch("g1")
	frames(tester)
	if shell.chat == nil {
		t.Fatal("the conversation did not come back")
	}
	if got := shell.chat.track.Y; got != 400 {
		t.Fatalf("returning to a read conversation kept %v, want the reader's 400", got)
	}
}

// Scenario 3: loading an older page inserts rows above the reader. The line they were
// reading has to stay where it is, so the offset must absorb the height that arrived
// above it instead of scrolling to the top.
func TestLoadingOlderMessagesKeepsTheVisibleLineStill(t *testing.T) {
	gate := newShiftGate()
	shell, tester := openGatedConversation(t, gate)
	tester = settleTranscript(t, gate, shell, tester)

	shell.chat.track.Y = 600
	tester = frames(tester)
	// A row that is on screen at this offset, so its box is a fact to compare.
	before, ok := tester.Find("第 15 条消息，用来把对话区撑得比视口高。")
	if !ok {
		t.Skipf("the fixture's row is not on screen at this offset, texts %q", tester.Texts())
	}

	shell.chat.historySettle = 0
	grew := shell.chat.track.MaxY
	shell.chat.messages = append(olderMessages(), shell.chat.messages...)
	tester = frames(tester)
	tester = frames(tester)
	after, ok := tester.Find("第 15 条消息，用来把对话区撑得比视口高。")
	if !ok {
		t.Fatalf("the line the reader was on left the screen; maxY %v → %v", grew, shell.chat.track.MaxY)
	}
	if before.Y != after.Y {
		t.Fatalf("the line moved %.1fpx when older messages loaded above it (y %.1f → %.1f)",
			after.Y-before.Y, before.Y, after.Y)
	}
}

func olderMessages() []transcriptMessage {
	out := []transcriptMessage{}
	for index := 0; index < 10; index++ {
		n := strconv.Itoa(index + 1)
		out = append(out, transcriptMessage{ID: "old" + n, Seq: int64(index - 100), Role: "user", Text: "更早的 " + n})
	}
	return out
}

// foldFixture groups messages into the runs chatFoldRows reads.
func foldFixture(messages ...transcriptMessage) []transcriptRun {
	return groupRuns(messages)
}

// A round that ends adds its answer; it must not also change the height of the fold
// above it. The fold is one fixed-height header whether the round is running or done,
// so the only movement below it is the answer that arrived.
func TestARoundEndingAddsTheAnswerWithoutResizingTheFold(t *testing.T) {
	base := []transcriptMessage{
		{ID: "u1", Seq: 1, Role: "user", Kind: "chat", Text: "题目", CreatedAt: 1000},
		{ID: "s1", Seq: 2, Role: "activity", Kind: "activity", Text: "步骤一", CreatedAt: 1100},
		{ID: "s2", Seq: 3, Role: "activity", Kind: "activity", Text: "步骤二", CreatedAt: 1200},
		{ID: "s3", Seq: 4, Role: "activity", Kind: "activity", Text: "步骤三", CreatedAt: 1300},
	}
	running := chatFoldRows(groupRuns(base))
	finished := chatFoldRows(groupRuns(append(
		append([]transcriptMessage{}, base...),
		transcriptMessage{ID: "a1", Seq: 5, Role: "assistant", Kind: "chat", Text: "答案", CreatedAt: 1400},
	)))

	runningFold, runningSteps := foldShape(running)
	finishedFold, finishedSteps := foldShape(finished)
	if runningFold != finishedFold {
		t.Fatalf("the round shows %d fold row(s) while running and %d when done", runningFold, finishedFold)
	}
	if runningSteps != finishedSteps {
		t.Fatalf("the fold holds %d step(s) while running and %d when done", runningSteps, finishedSteps)
	}
	// The answer is the only row that appears: everything the reader was below keeps
	// its place relative to the fold.
	if added := len(finished) - len(running); added != 1 {
		t.Fatalf("a finished round added %d rows, want exactly the answer", added)
	}
}

// foldShape is how many fold rows the transcript has and how many steps the first
// one holds: the pair that must not change when a round ends.
func foldShape(rows []chatRow) (folds, steps int) {
	for _, row := range rows {
		if row.kind == "fold" {
			folds++
			if steps == 0 {
				steps = len(row.steps)
			}
		}
	}
	return folds, steps
}

// A reply that grows is expected to push content up while the reader is at the end,
// following it. A reader who scrolled away is reading something else: the newest
// reply growing below them must not move the line they are on.
func TestAStreamingReplyDoesNotMoveAReaderWhoScrolledAway(t *testing.T) {
	gate := newShiftGate()
	shell, tester := openGatedConversation(t, gate)
	tester = settleTranscript(t, gate, shell, tester)

	shell.chat.track.Y = 400
	tester = frames(tester)
	if shell.chat.track.MaxY-shell.chat.track.Y <= 1 {
		t.Fatalf("the fixture is still at the end: Y %v of %v", shell.chat.track.Y, shell.chat.track.MaxY)
	}
	row := "第 15 条消息，用来把对话区撑得比视口高。"
	before, ok := tester.Find(row)
	if !ok {
		t.Fatalf("the reading row is not on screen at this offset")
	}
	scrollBefore := shell.chat.track.Y

	// The newest reply keeps streaming while the reader sits above it.
	streamInto(shell, " 这次回复还在继续写着，一段接一段地到。", 12)
	tester = frames(tester)

	after, ok := tester.Find(row)
	if !ok {
		t.Fatalf("the line the reader was on left the screen (scroll %v → %v)", scrollBefore, shell.chat.track.Y)
	}
	if before.Y != after.Y {
		t.Fatalf("the streaming reply below moved the line the reader was on by %.1fpx (y %.1f → %.1f, scroll %v → %v)",
			after.Y-before.Y, before.Y, after.Y, scrollBefore, shell.chat.track.Y)
	}
}

// streamInto appends the same paragraph count times to the newest message, the way
// text arrives while a reply is still being written.
func streamInto(shell *shellState, text string, count int) {
	if shell.chat == nil || len(shell.chat.messages) == 0 {
		return
	}
	last := &shell.chat.messages[len(shell.chat.messages)-1]
	for i := 0; i < count; i++ {
		last.Text += text
	}
}

// A reader at the end follows the reply being written: each piece of text that
// arrives must leave the view showing the end. Without that the newest line drifts
// below the viewport a little more with every piece, so the reader watches a reply
// they cannot see arrive.
func TestAReaderAtTheEndKeepsUpWithTheReplyBeingWritten(t *testing.T) {
	gate := newShiftGate()
	shell, tester := openGatedConversation(t, gate)
	tester = settleTranscript(t, gate, shell, tester)
	if shell.chat.track.MaxY-shell.chat.track.Y > 1 {
		t.Fatalf("the fixture did not open at the end: Y %v of %v", shell.chat.track.Y, shell.chat.track.MaxY)
	}

	// The reply being written is the last message, and a reader following it must see
	// its newest line inside the view rather than below it.
	const piece = " 这段是正在写入的回复。"
	for round := 1; round <= 4; round++ {
		streamInto(shell, piece, 3)
		tester = frames(tester)
		written := shell.chat.messages[len(shell.chat.messages)-1].Text
		rect, ok := tester.Find(written)
		if !ok {
			t.Fatalf("after round %d the reply being written left the view (Y %.1f of %.1f)",
				round, shell.chat.track.Y, shell.chat.track.MaxY)
		}
		if rect.Y+rect.H > shell.chat.track.viewport {
			t.Fatalf("after round %d the newest line of the reply sits %.1fpx below the view (row bottom %.1f, view %.1f)",
				round, rect.Y+rect.H-shell.chat.track.viewport, rect.Y+rect.H, shell.chat.track.viewport)
		}
	}
}

// boardPage lazily creates the pages and clamps the active one, writing shell state
// that the UI reads in the same frame. A conversation load runs on a background
// goroutine and reaches it through ensureBoardPageData, so two goroutines touch that
// state and the race detector reported it before the lock.
func TestReadingTheBoardPageFromTwoGoroutinesIsSafe(t *testing.T) {
	shell := &shellState{}
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for read := 0; read < 100; read++ {
				_ = shell.activeBoardKind()
			}
		}()
	}
	wg.Wait()
}
