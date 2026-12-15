package web

import "time"

// Page is what every page needs.
// PublicDemo: this copy is a public try-out (PUBLIC_DEMO=on): "Try it now" and links to the
// classroom apps are shown. Set once at start.
var PublicDemo bool

type Page struct {
	Title   string
	Teacher string // the signed-in teacher's name ("" on player pages)
	// For link previews (WhatsApp, X ...): one line about the page. Empty = no preview tags.
	Description string
}

// ---- Players -------------------------------------------------------------------------------

// GameInfo is what anyone with the code may see before joining.
type GameInfo struct {
	Code          string
	Kind          string // "quiz" or "tour"
	Title         string
	QuestionCount int
	ShareLink     string // a showcase game: its link that never closes
	Live          bool   // a live quiz: everyone answers each question together
}

type Question struct {
	ID      string
	Kind    string // choose, right-wrong, find-mistake
	Prompt  string
	Options []string
	Level   string
}

type QuizStep struct {
	Code     string
	Title    string
	Name     string
	Number   int // 1-based
	Total    int
	Score    int
	Question Question
}

type QuizFeedback struct {
	Code    string
	Correct bool
	Chosen  string
	Right   string
	Why     string
	Score   int
	Last    bool
}

type RankRow struct {
	Name  string
	Score int
	Me    bool
}

type QuizDone struct {
	Code    string
	Title   string
	Name    string
	Score   int
	Right   int
	Total   int
	Ranking []RankRow
}

type TourTask struct {
	ID         string
	Kind       string // photo, write, audio, talk
	Prompt     string
	WordTarget int
	Sentences  int // full sentences wanted (checked before saving)
	Answer     string
	Saved      bool
	// A sentence check that failed: the answer in pieces, Bad ones get a squiggly line.
	Squiggles []Piece
}

// Piece: part of an answer; Bad = a sentence that isn't a full one (squiggly line, nothing else said).
type Piece struct {
	Text string
	Bad  bool
}

type TourStop struct {
	ID       string
	Name     string
	Area     string
	Clue     string
	Lat, Lng float64
	RadiusM  int
	Reached  bool
	Tasks    []TourTask
	Problem  string // "You aren't there yet (about 120 m away)."
}

type TourPlay struct {
	Code        string
	Title       string
	Description string
	Level       string
	Name        string
	Aim         int
	Reached     int
	MeetingName string
	MeetingLat  float64
	MeetingLng  float64
	Stops       []TourStop
	InOrder     bool // treasure hunt: only the stops reached and the next one are shown
	Goal        int  // stops that make the whole tour (the aim, or fewer when the tour is short)
	Hidden      int  // in order: how many stops are still a surprise
	Final       *FinalTask
}

// FinalTask: the longer writing once the stops are done ("Describe your day").
type FinalTask struct {
	Prompt     string
	WordTarget int
	Open       bool // the stops are done
	Answer     string
	Saved      bool
}

// ---- Teachers ------------------------------------------------------------------------------

type SignIn struct {
	Next    string
	Problem string
	Email   string
	Notice  string
	SignUp  bool
}

type QuizSetItem struct {
	ID      string
	Name    string
	Levels  string
	Quizzes int
	Created time.Time
}

type TourItem struct {
	ID      string
	Title   string
	Level   string
	Stops   int
	Created time.Time
}

type GameItem struct {
	Code    string
	Kind    string
	Title   string
	Players int
	Open    bool
	Closes  time.Time
}

type ClassSetItem struct {
	ID       string
	Title    string
	Level    string
	Students int
	Created  time.Time
}

type TeachHome struct {
	Name      string
	Role      string
	QuizSets  []QuizSetItem
	Tours     []TourItem
	Games     []GameItem
	ClassSets []ClassSetItem
	// Question sets the teacher can show on the board: their own, copies and public picks.
	QuestionSets []QuestionSetItem
	MCPURL       string
	APIDocs      string
	Guest        bool       // a "Try it now" account: no password, so it can't connect an assistant
	Status       HomeStatus // has their assistant connected and made something yet
	// The example quiz set (or their oldest), for "Start the example quiz".
	ExampleQuizID string
}

type HomeStatus struct {
	Connected bool
	Made      bool
}

type TeacherQuestion struct {
	Kind    string
	Level   string
	Prompt  string
	Options []string
	Answer  int
	Why     string
}

type TeacherQuiz struct {
	Number    int
	Questions []TeacherQuestion
}

type QuizSetView struct {
	CanShowcase bool // an admin: show "Add to showcase"
	ID          string
	Name        string
	Grammar     map[string]string
	Quizzes     []TeacherQuiz
}

type TeacherStop struct {
	Name       string
	Area       string
	Clue       string
	Lat, Lng   float64
	RadiusM    int
	BackupCode string
	Tasks      []TourTask
}

type TourView struct {
	CanShowcase bool // an admin: show "Add to showcase"
	ID          string
	Title       string
	Description string
	Level       string
	Aim         int
	MeetingName string
	Stops       []TeacherStop
}

type PlayerResult struct {
	ID      string
	Name    string
	Score   int // quiz: points
	Done    int // quiz: questions answered; tour: stops reached
	Answers []TourAnswerView
}

type TourAnswerView struct {
	Stop   string
	Task   string
	Answer string
}

type GameView struct {
	Code    string
	Kind    string
	Title   string
	PlayURL string
	QRSVG   string // an <svg> of PlayURL, made by the server
	Open    bool
	Locked  bool // no new players may join
	Closes  time.Time
	Total   int // quiz: questions; tour: aim
	Players []PlayerResult
	Live    bool // a live quiz (the page is the teacher's live screen)
}

type ClassSetStudent struct {
	Name     string
	Level    string
	Summary  string
	Areas    []AreaLevel
	Text     string
	Problems []CorrectionView
}

type AreaLevel struct {
	Area    string
	Level   string
	Comment string
}

type CorrectionView struct {
	Original    string
	Corrected   string
	Explanation string
}

type ClassSetView struct {
	ID       string
	Title    string
	Level    string
	Task     string
	Students []ClassSetStudent
}

type Consent struct {
	AuthorizationID string
	Client          string
	ClientSite      string
	RedirectTo      string
	Teacher         string
	Problem         string
	Assistant       string // "Claude", "ChatGPT" ... when the sign-in goes back to a known assistant
}

type QuestionSetItem struct {
	ID        string
	Name      string
	Levels    string
	Questions int
	Pick      bool // someone else's public set
}

// BoardView is one question on the classroom screen (Number = Total+1: "That's all").
type BoardView struct {
	Name      string
	Number    int
	Total     int
	Text      string
	FollowUps []string
	Next      string // "" after the last question
	Back      string
	Again     string // a new shuffle
}

// StatsView is the admins' page of how far new teachers get.
type StatsView struct {
	Rows []StatsRow
}

type StatsRow struct {
	Name              string
	Week, Month, Ever int
}

// SetQuestionView is one speaking question of a question set.
type SetQuestionView struct {
	Text      string
	Level     string
	FollowUps []string
	Off       bool // switched off: kept, but not shown on the board
}

// QuestionSetView is the teacher's own view of a question set (/question-sets/{id}).
type QuestionSetView struct {
	CanShowcase bool // an admin: show "Add to showcase"
	ID          string
	Name        string
	Purpose     string
	Levels      string
	Sharing     string // private, link or public
	ShareLink   string
	CopiedFrom  string
	Pick        bool // someone else's public set
	Questions   []SetQuestionView
}

// ReadingTextView is the teacher's own view of a reading text (/reading-texts/{id}).
type ReadingTextView struct {
	Title     string
	Level     string
	Parts     []string
	Questions []ReadingQuestionView
	Words     []string // "word: meaning"
	Finds     []string // "question → answer"
}

// ReadingQuestionView is one question about a reading text.
type ReadingQuestionView struct {
	Prompt  string
	Options []string
	Answer  int
	Needs   string // "Parts 1 and 3"
}

// SharedSetView is a set opened from a share link (/question-sets/shared/{code}).
type SharedSetView struct {
	Code      string
	Name      string
	Purpose   string
	Levels    string
	Owner     string
	CanCopy   bool // a teacher is signed in
	Questions []SetQuestionView
}

// ---- Showcase ------------------------------------------------------------------------------

// ShowcaseItem is one hand-picked quiz, tour or question set on /showcase.
type ShowcaseItem struct {
	Slug    string
	Kind    string // quiz, tour, question_set
	Title   string
	Summary string
	Level   string
	Size    int // questions or stops
}

type ShowcaseView struct {
	Kind    string // the chosen filter: "", quiz, tour, question_set
	Items   []ShowcaseItem
	Admin   bool   // may remove items
	Added   string // the link name just added (a "done" note)
	BaseURL string // this server's address, for the links to copy
}

// ---- Live quiz -----------------------------------------------------------------------------

// How often a live quiz's phones and the teacher's screen ask the server what has changed.
const LIVE_CHECK = "every 2s"

// Seconds a question can have in a live quiz (the start form's choices), set from the server's
// settings at start.
var (
	QuestionSeconds        []int
	DefaultQuestionSeconds int
)

type LiveRank struct {
	Name  string
	Score int
	Place int
	Me    bool
}

type LiveWho struct {
	Name     string
	Answered bool
}

// LiveView: a live quiz as a phone or the teacher's screen shows it.
type LiveView struct {
	Code     string
	Title    string
	Name     string // the player ("" on the teacher's screen)
	Stage    string // lobby, question, answer, end
	Number   int    // the question (1-based)
	Total    int
	Seconds  int
	MsLeft   int // on the clock: until the question closes, or until the next one opens
	Paused   bool
	Auto     bool // moves on by itself after each answer
	Answered int  // players who have answered this question
	Players  int
	Question Question
	Answer   int    // the right option, once the question has closed (else -1)
	Why      string // once the question has closed
	Counts   []int  // how many chose each option, once it has closed
	Choice   int    // the player's choice for this question (-1: none yet)
	Correct  bool
	Gained   int // points for this question
	Streak   int // right answers in a row
	Score    int
	Place    int
	Right    int // at the end: questions right
	Top      []LiveRank
	Mine     *LiveRank // the player's own row when they aren't in Top
	Lobby    []string  // names in the waiting room
	Key      string    // changes when the page must change (else the server answers 204)
	// The teacher's screen
	Open    bool
	Who     []LiveWho
	PlayURL string
	QRSVG   string
}
