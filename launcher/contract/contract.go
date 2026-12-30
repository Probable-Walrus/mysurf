package contract

import (
	"surflauncher/internal/settings"
)

type State struct {
	Run   string `json:"run"` // new each time the app starts; tells an old page to reload
	Seq   uint64 `json:"seq"` // goes up with every change; the page ignores older ones that arrive late
	List  int    `json:"list"`
	Setup Setup  `json:"setup"`

	Settings      settings.Settings `json:"settings"`
	Recommended   settings.Settings `json:"recommended"`
	RestartNeeded bool              `json:"restartNeeded"`

	Server *Server `json:"server"` // null while the server is off
	Job    *Job    `json:"job"`    // null when nothing is being launched

	Favorites []string          `json:"favorites"`
	Recent    []string          `json:"recent"`
	Completed []string          `json:"completed"`
	Best      map[string]int    `json:"best"` // finished runs: best time in milliseconds. Finished also means completed
	Records   map[string]Record `json:"records"`
	NewRuns   []string          `json:"newRuns"`
	Installed map[string]int64  `json:"installed"`
	FreeBytes int64             `json:"freeBytes"`
	Importing bool              `json:"importing"`
	Updates   Updates           `json:"updates"`
	Removed   bool              `json:"removed"` // uninstalled: the app is about to end
	Left      []string          `json:"left"`    // folders that are still there after that
}

type Record struct {
	Time    int    `json:"time"` // milliseconds, measured between the zones of your own server
	Player  string `json:"player"`
	Problem string `json:"problem"`
}

type Analysis struct {
	Stages   bool      `json:"stages"`
	PB       int       `json:"pb"` // 0 = the map was never finished
	Gain     int       `json:"gain"`
	Compared bool      `json:"compared"`
	Sections []Section `json:"sections"`
}

type Section struct {
	Number int    `json:"number"`
	Gain   int    `json:"gain"`
	PB     *Try   `json:"pb"`
	Best   *Try   `json:"best"`
	WR     *Try   `json:"wr"`
	Spots  []Spot `json:"spots"`
}

type Try struct {
	Time    int    `json:"time"`
	When    int64  `json:"when"`
	OfPB    bool   `json:"ofPB"`
	Retried bool   `json:"retried"` // Time includes earlier tries, which Path doesn't show
	Path    []byte `json:"path"`    // 32-bit floats, five for each point: seconds, x, y, z, and 1 if a teleport leads there
}

type Spot struct {
	Pos  [3]float32 `json:"pos"`
	From int        `json:"from"`
	Lost int        `json:"lost"`
}

type Setup struct {
	Done                 bool   `json:"done"`
	Installing           bool   `json:"installing"`
	Parts                []Part `json:"parts"`
	Error                string `json:"error"`
	GameDir              string `json:"gameDir"`
	ServerDir            string `json:"serverDir"`
	RecommendedServerDir string `json:"recommendedServerDir"`
}

type Part struct {
	Name     string  `json:"name"`
	Progress float64 `json:"progress"`
}

type Server struct {
	Map     string   `json:"map"`
	Tick    int      `json:"tick"`
	Connect string   `json:"connect"`
	Off     []string `json:"off"`
}

const (
	StepDownload = "download"
	StepServer   = "server"
	StepGame     = "game"
)

type Job struct {
	Map      string `json:"map"`
	Step     string `json:"step"`
	Got      int64  `json:"got"`
	Total    int64  `json:"total"`
	Changing bool   `json:"changing"`
	Updating bool   `json:"updating"` // during the server step: Steam is updating the game server. Got is then a percentage of Total
	Error    string `json:"error"`
	Detail   string `json:"detail"`
}

type Updates struct {
	Available []string `json:"available"`
	CanUndo   bool     `json:"canUndo"`
	Busy      bool     `json:"busy"`
}

type Folder struct {
	OK        bool   `json:"ok"`
	Message   string `json:"message"`
	FreeBytes int64  `json:"freeBytes"`
}

const (
	GameFolder   = "game"
	ServerFolder = "server"
	MapFile      = "map"
)

type Backend interface {
	State() State
	// Subscribe's channel gets a value after changes. It may skip some, so always read State for the latest.
	Subscribe() (changed <-chan struct{}, stop func())

	Launch(mapName string) error
	Cancel() error
	Dismiss() error
	Restart() error
	Stop() error

	SaveSettings(settings.Settings) error
	SetFavorite(mapName string, on bool) error
	SetCompleted(mapName string, on bool) error
	RemoveMap(mapName string) error
	ImportMap(path string) (mapName string, err error)
	UpdatePlugins() error
	UndoPlugins() error

	SetProperties(mapName string, tier, maxVelocity int) error
	SetPicture(mapName string, jpeg []byte) error
	Seen(mapName string) error

	Analyze(mapName string) (Analysis, error)
	Mesh(mapName string) ([]byte, error)

	CheckFolder(kind, path string) (Folder, error)
	Browse(kind string) (string, error)
	Install(gameDir, serverDir string) error
	Diagnostics() (string, error)
	Uninstall() error
}

type Error struct {
	Status  int                  `json:"-"`
	Message string               `json:"message"`
	Fields  settings.FieldErrors `json:"fields,omitempty"`
}

func (e *Error) Error() string { return e.Message }
