// Package tui is the interactive menu: pick a title, pick volumes, watch the download, check for
// chapters and keep the cookies fresh without remembering a single command.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mimic890/yomibako/internal/app"
	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/check"
	"github.com/Mimic890/yomibako/internal/cookies"
	"github.com/Mimic890/yomibako/internal/logx"
	"github.com/Mimic890/yomibako/internal/pipeline"
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/state"
)

// Run starts the menu for a project directory.
func Run(home string) error {
	a, err := app.Open(home)
	if err != nil {
		return err
	}
	// The program runs on the alternate screen, so a log line printed the usual way lands on top of
	// a box and eats part of it. Logs go into the pane instead.
	sink := &logSink{}
	logx.SetOutput(sink)
	defer logx.SetOutput(os.Stdout)

	program := tea.NewProgram(newModel(a, sink), tea.WithAltScreen())
	_, err = program.Run()
	return err
}

// logSink keeps the last log lines for the pane at the bottom of the download screen.
type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// "2026/12/08 12:25:01 [INFO] ..." -> "12:25:01 [INFO] ...": the date is dead weight here.
		if len(line) > 11 && line[4] == '/' && line[10] == ' ' {
			line = line[11:]
		}
		s.add(line)
	}
	return len(p), nil
}

func (s *logSink) add(line string) {
	s.lines = append(s.lines, line)
	if len(s.lines) > 400 {
		s.lines = s.lines[len(s.lines)-400:]
	}
}

// addf writes a line of the utility's own next to the pipeline's log.
func (s *logSink) addf(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.add(time.Now().Format("15:04:05") + " " + fmt.Sprintf(format, args...))
}

func (s *logSink) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = nil
}

func (s *logSink) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.lines))
	copy(out, s.lines)
	return out
}

var (
	styleBorder = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	styleTitle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("45"))
	styleAccent = lipgloss.NewStyle().Foreground(lipgloss.Color("45"))
	styleMuted  = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleHelp   = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	styleOK     = lipgloss.NewStyle().Foreground(lipgloss.Color("46"))
	styleWarn   = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	styleErr    = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	stylePick   = lipgloss.NewStyle().Background(lipgloss.Color("237")).Foreground(lipgloss.Color("255"))
	styleBarOn  = lipgloss.NewStyle().Foreground(lipgloss.Color("46"))
	styleBarOff = lipgloss.NewStyle().Foreground(lipgloss.Color("236"))
)

type screen int

const (
	screenMenu screen = iota
	screenURL
	screenVolumes
	screenProgress
	screenDone
	screenTitles
	screenCheck
	screenCookies
	screenCookieInput
	screenInfo
	screenAdded
	screenLayout
	screenFormat
	screenSync
	screenPick
	screenUpdate
	screenDelete
)

type menuItem struct {
	title string
	hint  string
}

var menu = []menuItem{
	{"Добавить тайтл", "карточка и запись в state.json, без скачивания"},
	{"Скачать тайтл", "выбрать тома, раскладку и формат"},
	{"Мои тайтлы", "что уже скачано и куда"},
	{"Проверить новые главы", "спросить сайты по записям в state.json"},
	{"Синхронизация", "сайт, state.json и файлы на диске"},
	{"Куки", "любые файлы в cookies/: строка Cookie или экспорт"},
	{"Папка проекта", "где лежат конфиг, state и файлы"},
	{"Выход", ""},
}

// messages
type volumesMsg struct {
	src     source.Source
	title   source.Title
	volumes []build.Volume
	err     error
}

// unitMsg says which file is being built right now: the volume counter was zeroed by chapter
// messages before, and the screen kept showing "том 1 из 1" while the third volume was in flight.
type unitMsg struct {
	index    int
	total    int
	label    string
	chapters int
}

type chapterMsg struct {
	done  int
	total int
	text  string
}

type bytesMsg struct{ bytes int }

type fileMsg struct {
	done   int
	total  int
	result pipeline.Result
}

type logTickMsg struct{}

type downloadMsg struct {
	results []pipeline.Result
	err     error
	dur     time.Duration
}

// retry is the download that failed, kept so fresh cookies can restart exactly it: same title, same
// volumes, same layout and format, with the volumes that did land skipped as usual.
type retry struct {
	link     string
	labels   []string
	chapters int
	layout   string
	format   string
	update   string
}
type checkMsg struct{ reports []check.Report }
type syncMsg struct{ reports []app.SyncTitle }
type addedMsg struct {
	info app.Info
	err  error
}
type cookieSavedMsg struct {
	name  string
	count int
	err   error
}

// Model is the whole UI state.
type Model struct {
	app    *app.App
	home   string
	sink   *logSink
	screen screen
	width  int
	height int
	cursor int

	menuItems []menuItem
	input     textinput.Model
	inputFor  string
	// area is the cookie editor: a cookies.txt is a block of tab separated lines, and the
	// single-line field turned a paste into one unparsable line.
	area textarea.Model

	spinner spinner.Model

	src     source.Source
	title   source.Title
	link    string
	volumes []build.Volume
	chosen  map[string]bool
	pick    int

	flow       string
	added      app.Info
	pickTitles []state.Title
	pickCursor int
	layouts    []string
	layoutPick int
	formats    []string
	formatPick int
	layout     string
	format     string

	// update is what to do with a file that already exists: append or rebuild. updates and
	// updatePick drive the question, preselect is what the news list wants checked.
	update     string
	updates    []string
	updatePick int
	preselect  []string

	// newsCursor and titleCursor walk the lists of the check screen and of the titles screen.
	newsCursor  int
	titleCursor int

	// The two title lists share a search line and a sort order. Both are view state: nothing about
	// them is written into state.json, and they live until the program exits.
	filter    string
	searching bool
	sortBy    sortMode

	// deleteTarget is the title the delete question asks about, deleteFrom the list to go back to.
	deleteTarget state.Title
	deleteFrom   screen
	deletePick   int

	// progress
	startedAt    time.Time
	unitIndex    int
	totalUnits   int
	unitLabel    string
	chapters     int
	allChapters  int
	chaptersDone int
	totalChaps   int
	bytes        int64
	currentText  string
	logLines     []string

	results []pipeline.Result
	dur     time.Duration
	reports []check.Report
	syncs   []app.SyncTitle
	cookies []app.CookieInfo

	err     error
	busy    bool
	status  string
	channel chan tea.Msg
	cancel  context.CancelFunc

	// fixCookie is set while the user pastes cookies because the last request was turned away.
	fixCookie bool
	// resume is what to restart once the cookies are saved.
	resume *retry
}

func newModel(a *app.App, sink *logSink) *Model {
	input := textinput.New()
	input.Placeholder = "https://ranobelib.me/ru/book/..."
	input.CharLimit = 0
	input.Prompt = "> "

	area := textarea.New()
	area.Placeholder = "вставь строку Cookie: ***; ..."
	area.CharLimit = 0
	area.ShowLineNumbers = false
	area.Prompt = ""
	area.SetWidth(60)
	area.SetHeight(4)

	spin := spinner.New()
	spin.Spinner = spinner.Dot
	spin.Style = styleAccent

	return &Model{
		app:       a,
		home:      a.Config.ProjectDir,
		sink:      sink,
		screen:    screenMenu,
		menuItems: menu,
		input:     input,
		area:      area,
		spinner:   spin,
		chosen:    map[string]bool{},
	}
}

func (m *Model) Init() tea.Cmd { return nil }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case logTickMsg:
		m.logLines = m.sink.snapshot()
		if m.screen == screenProgress {
			return m, m.logTick()
		}
		return m, nil
	case volumesMsg:
		m.busy = false
		m.status = ""
		if msg.err != nil {
			m.err = msg.err
			m.preselect = nil
			return m, nil
		}
		m.src, m.title, m.volumes = msg.src, msg.title, msg.volumes
		m.chosen = map[string]bool{}
		for _, label := range m.preselect {
			for _, volume := range m.volumes {
				if volume.Label == label {
					m.chosen[label] = true
					break
				}
			}
		}
		m.preselect = nil
		m.pick = 0
		m.screen = screenVolumes
		return m, nil
	case addedMsg:
		m.busy = false
		m.status = ""
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.added = msg.info
		m.screen = screenAdded
		return m, nil
	case unitMsg:
		m.unitIndex = msg.index
		m.totalUnits = msg.total
		m.unitLabel = msg.label
		m.allChapters = msg.chapters
		m.chapters = 0
		m.currentText = ""
		m.sink.addf("%s: главы %d", msg.label, msg.chapters)
		return m, m.wait()
	case bytesMsg:
		m.bytes += int64(msg.bytes)
		return m, m.wait()
	case chapterMsg:
		m.chapters = msg.done
		m.allChapters = msg.total
		if msg.text != "" {
			m.currentText = msg.text
		}
		return m, m.wait()
	case fileMsg:
		m.chaptersDone += msg.result.Chapters
		m.results = append(m.results, msg.result)
		m.chapters = 0
		m.currentText = ""
		return m, m.wait()
	case downloadMsg:
		m.busy = false
		m.results = msg.results
		m.dur = msg.dur
		m.err = msg.err
		m.fixCookie = false
		if msg.err == nil {
			// Nothing is left to restart: the next download picks its own volumes again.
			m.resume = nil
		}
		m.screen = screenDone
		m.logLines = m.sink.snapshot()
		return m, nil
	case checkMsg:
		m.busy = false
		m.reports = msg.reports
		m.newsCursor = 0
		m.screen = screenCheck
		return m, nil
	case syncMsg:
		m.busy = false
		m.syncs = msg.reports
		m.screen = screenSync
		return m, nil
	case cookieSavedMsg:
		m.busy = false
		if msg.err != nil {
			m.err = msg.err
			m.status = ""
			return m, nil
		}
		m.cookies = m.app.Cookies()
		if m.fixCookie {
			// The cookies came in because a request was refused: try that request again right away.
			m.status = fmt.Sprintf("куки %s сохранены: %d шт, повторяю", m.app.Registry.Label(msg.name), msg.count)
			m.sink.addf("куки %s обновлены, повторяю запрос", m.app.Registry.Label(msg.name))
			if cmd := m.retryAfterCookie(); cmd != nil {
				return m, cmd
			}
			m.fixCookie = false
			m.screen = screenCookies
			return m, nil
		}
		m.screen = screenCookies
		m.status = fmt.Sprintf("куки %s сохранены: %d штук", m.app.Registry.Label(msg.name), msg.count)
		return m, nil
	}
	return m, nil
}

func (m *Model) handleKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.String() == "ctrl+c" {
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	}

	// The site turned the request away: enter opens the field for fresh cookies on any screen the
	// error is shown over, and the retry starts by itself once they are saved.
	if m.err != nil && key.String() == "enter" && m.screen != screenCookieInput && !m.searching && errors.Is(m.err, source.ErrCredentials) {
		if cmd, ok := m.openCookieFix(); ok {
			return m, cmd
		}
	}

	switch m.screen {
	case screenMenu:
		return m.keyMenu(key)
	case screenURL:
		return m.keyInput(key, "url")
	case screenCookieInput:
		return m.keyInput(key, "cookie")
	case screenVolumes:
		return m.keyVolumes(key)
	case screenLayout:
		return m.keyLayout(key)
	case screenFormat:
		return m.keyFormat(key)
	case screenSync:
		return m.keySync(key)
	case screenPick:
		return m.keyPick(key)
	case screenDelete:
		return m.keyDelete(key)
	case screenCheck:
		return m.keyCheck(key)
	case screenTitles:
		return m.keyTitles(key)
	case screenUpdate:
		return m.keyUpdate(key)
	case screenProgress:
		if key.String() == "esc" && m.cancel != nil {
			m.cancel()
			m.status = "останавливаю после текущей главы"
			m.sink.addf("остановка после текущей главы")
		}
		return m, nil
	case screenDone:
		if key.String() == "esc" || key.String() == "q" || key.String() == "enter" {
			m.err = nil
			m.status = ""
			if m.flow == "news" {
				// The download started from the news list: go back to it, with the title it just
				// grew refreshed, instead of dropping the user into the menu.
				m.refreshReport()
				m.screen = screenCheck
				return m, nil
			}
			m.screen = screenMenu
		}
		return m, nil
	case screenInfo, screenAdded:
		if key.String() == "esc" || key.String() == "q" || key.String() == "enter" {
			m.err = nil
			m.screen = screenMenu
			m.status = ""
		}
		return m, nil
	case screenCookies:
		return m.keyCookies(key)
	}
	return m, nil
}

func (m *Model) keyMenu(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.menuItems)-1 {
			m.cursor++
		}
	case "q":
		return m, tea.Quit
	case "enter", " ":
		return m.choose(m.cursor)
	}
	return m, nil
}

func (m *Model) choose(index int) (tea.Model, tea.Cmd) {
	m.err = nil
	m.status = ""
	switch index {
	case 0:
		m.flow = "add"
		m.input.SetValue("")
		m.input.Placeholder = "https://ranobelib.me/ru/book/..."
		m.input.Focus()
		m.screen = screenURL
		return m, textinput.Blink
	case 1:
		if len(m.app.State.Titles) == 0 {
			m.status = "сначала добавь тайтл: «Добавить тайтл» или yomibako add <ссылка>"
			return m, nil
		}
		m.flow = "get"
		m.pickTitles = m.app.State.Titles
		m.pickCursor = 0
		m.startList()
		m.screen = screenPick
		return m, nil
	case 2:
		m.startList()
		m.screen = screenTitles
		return m, nil
	case 3:
		m.busy = true
		m.flow = ""
		m.newsCursor = 0
		m.screen = screenCheck
		return m, m.startCheck()
	case 4:
		m.busy = true
		m.screen = screenSync
		return m, m.startSync()
	case 5:
		m.cookies = m.app.Cookies()
		m.screen = screenCookies
		m.cursor = 0
		return m, nil
	case 6:
		m.screen = screenInfo
		return m, nil
	default:
		return m, tea.Quit
	}
}

func (m *Model) keyInput(key tea.KeyMsg, purpose string) (tea.Model, tea.Cmd) {
	// A pasted cookies.txt never reaches the editor as is: the widget turns tabs into spaces, and an
	// export is tab separated, so the whole line became unparsable. The paste is folded into one
	// Cookie header here, and the user sees exactly what is going to be written.
	if purpose == "cookie" && key.Paste {
		m.pasteCookie(string(key.Runes))
		return m, nil
	}
	switch key.String() {
	case "esc":
		m.input.Blur()
		m.area.Blur()
		m.screen = screenMenu
		if purpose == "cookie" {
			m.screen = screenCookies
		}
		if m.fixCookie {
			// The user backed out of the paste: the error stays, but the dialog does not.
			m.fixCookie = false
			m.resume = nil
		}
		return m, nil
	case "enter":
		value := strings.TrimSpace(m.input.Value())
		if purpose == "cookie" {
			value = strings.TrimSpace(m.area.Value())
		}
		if value == "" {
			return m, nil
		}
		m.input.Blur()
		if purpose == "url" {
			m.link = value
			m.busy = true
			m.status = "читаю тайтл..."
			if m.flow == "add" {
				return m, m.addTitle(value)
			}
			return m, m.loadVolumes(value)
		}
		m.busy = true
		m.status = "сохраняю куки..."
		name := m.inputFor
		m.area.Blur()
		return m, m.saveCookie(name, []byte(value))
	}

	var cmd tea.Cmd
	if purpose == "cookie" {
		m.area, cmd = m.area.Update(key)
		return m, cmd
	}
	m.input, cmd = m.input.Update(key)
	return m, cmd
}

// openCookieField empties the editor for the next paste. The field is a textarea on purpose: a
// cookies.txt is several tab separated lines, and collapsing them into one line made the export
// unparsable.
func (m *Model) openCookieField(placeholder string) tea.Cmd {
	m.area.SetValue("")
	m.area.Placeholder = placeholder
	return m.area.Focus()
}

// pasteCookie turns a pasted header or browser export into the one Cookie line the source will get.
func (m *Model) pasteCookie(text string) {
	header, err := cookies.Normalize([]byte(text), m.app.Registry.Hosts(m.inputFor))
	if err != nil {
		m.err = err
		return
	}
	if strings.TrimSpace(header) == "" {
		// The export belongs to other sites: saving it would wipe the source's cookies.
		m.err = fmt.Errorf("во вставке нет кук для %s", m.app.Registry.Host(m.inputFor))
		return
	}
	m.err = nil
	m.area.SetValue(header)
	m.status = "вставлено кук: " + strconv.Itoa(len(strings.Split(header, "; ")))
}

func (m *Model) keyVolumes(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	total := len(m.volumes)
	switch key.String() {
	case "esc":
		if m.flow == "news" {
			// The walk started from the news list: back to it, not to the main menu.
			m.screen = screenCheck
			m.status = ""
			return m, nil
		}
		m.screen = screenMenu
		return m, nil
	case "up", "k":
		if m.pick > 0 {
			m.pick--
		}
	case "down", "j":
		if m.pick < total-1 {
			m.pick++
		}
	case " ":
		if total > 0 {
			label := m.volumes[m.pick].Label
			m.chosen[label] = !m.chosen[label]
		}
	case "a":
		if len(m.chosen) == total {
			m.chosen = map[string]bool{}
			return m, nil
		}
		all := make(map[string]bool, total)
		for _, volume := range m.volumes {
			all[volume.Label] = true
		}
		m.chosen = all
	case "n":
		// Everything that is not recorded yet.
		recorded := m.app.State.Find(m.src.Name(), m.title.Slug)
		m.chosen = map[string]bool{}
		for _, volume := range m.volumes {
			if recorded == nil || !m.app.Built(recorded, volume.Label) {
				m.chosen[volume.Label] = true
			}
		}
	case "enter":
		selected := make([]string, 0, len(m.chosen))
		for _, volume := range m.volumes {
			if m.chosen[volume.Label] {
				selected = append(selected, volume.Label)
			}
		}
		if len(selected) == 0 {
			m.status = "ничего не выбрано: пробел отмечает том, a - все"
			return m, nil
		}
		m.layouts = app.LayoutsFor(m.src.Kind())
		m.layoutPick = 0
		m.screen = screenLayout
		m.status = fmt.Sprintf("выбрано томов: %d", len(selected))
		return m, nil
	}
	return m, nil
}

// keyLayout picks how the title is split into files.
func (m *Model) keyLayout(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.screen = screenVolumes
		m.status = ""
	case "up", "k":
		if m.layoutPick > 0 {
			m.layoutPick--
		}
	case "down", "j":
		if m.layoutPick < len(m.layouts)-1 {
			m.layoutPick++
		}
	case "enter":
		m.layout = m.layouts[m.layoutPick]
		m.formats = build.Formats(m.src.Kind())
		m.formatPick = 0
		m.screen = screenFormat
		m.status = ""
	}
	return m, nil
}

// keyFormat picks the file format and starts the download.
func (m *Model) keyFormat(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.screen = screenLayout
	case "up", "k":
		if m.formatPick > 0 {
			m.formatPick--
		}
	case "down", "j":
		if m.formatPick < len(m.formats)-1 {
			m.formatPick++
		}
	case "enter":
		m.format = m.formats[m.formatPick]
		selected, chapters := m.pending()
		if len(selected) == 0 {
			m.screen = screenVolumes
			m.status = "всё выбранное уже скачано: отметь другие тома"
			return m, nil
		}
		if m.needsUpdate(selected) {
			// A file already exists and lacks chapters: append or rebuild is a real choice, and a
			// rebuild costs a full download, so it is never guessed.
			m.updates = []string{app.UpdateAppend, app.UpdateRebuild}
			m.updatePick = 0
			if m.update == app.UpdateRebuild {
				m.updatePick = 1
			}
			m.screen = screenUpdate
			return m, nil
		}
		if m.update == "" {
			m.update = app.UpdateAppend
		}
		// The same request is kept so fresh cookies restart exactly it, not a fresh walk through
		// the menu.
		m.resume = &retry{link: m.link, labels: selected, chapters: chapters, layout: m.layout, format: m.format, update: m.update}
		return m, m.startSelected(selected, chapters, m.layout, m.format, m.update)
	}
	return m, nil
}

// startSelected begins the download of the given volumes: the counters, the progress screen and the
// job itself. It also runs again after the cookies of a refused request are replaced.
func (m *Model) startSelected(selected []string, chapters int, layout, format, update string) tea.Cmd {
	m.busy = true
	m.results = nil
	m.status = ""
	m.err = nil
	m.fixCookie = false
	m.unitIndex, m.totalUnits = 0, len(selected)
	m.chapters, m.allChapters = 0, 0
	m.chaptersDone = 0
	m.totalChaps = chapters
	m.bytes = 0
	m.unitLabel = ""
	m.currentText = ""
	m.startedAt = time.Now()
	m.screen = screenProgress
	m.sink.reset()
	m.sink.addf("старт: %d файлов, %d глав · %s · %s", len(selected), chapters,
		build.LayoutTitle(layout), build.FormatTitle(format))
	// A chapter layout makes one file per chapter, so the file counter is the chapter counter.
	if layout == build.LayoutChapters || layout == build.LayoutVolumeChapters {
		m.totalUnits = chapters
	}
	return tea.Batch(m.startDownload(selected, layout, format, update), m.logTick())
}

// pending is what the download will actually fetch: a volume whose file is already complete is
// left out, while a volume that only grew stays in with the chapters it is missing. Counting the
// whole selection made the screen promise more files than it got.
func (m *Model) pending() ([]string, int) {
	recorded := m.app.State.Find(m.src.Name(), m.title.Slug)
	labels := make([]string, 0, len(m.chosen))
	chapters := 0
	for _, volume := range m.volumes {
		if !m.chosen[volume.Label] {
			continue
		}
		if recorded != nil && m.app.Built(recorded, volume.Label) {
			plan := *recorded
			plan.Layout = m.layout
			missing := check.Missing(plan, volume)
			if len(missing) == 0 {
				continue
			}
			labels = append(labels, volume.Label)
			chapters += len(missing)
			continue
		}
		labels = append(labels, volume.Label)
		chapters += len(volume.Chapters)
	}
	return labels, chapters
}

// keyPick chooses a tracked title to download.
func (m *Model) keyPick(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.searching {
		return m.keySearch(key)
	}
	visible := m.viewedTitles()
	switch key.String() {
	case "esc", "q":
		if key.String() == "esc" && strings.TrimSpace(m.filter) != "" {
			m.filter = ""
			m.pickCursor = 0
			return m, nil
		}
		m.leaveList()
		m.screen = screenMenu
	case "up", "k":
		if m.pickCursor > 0 {
			m.pickCursor--
		}
	case "down", "j":
		if m.pickCursor < len(visible)-1 {
			m.pickCursor++
		}
	case "/":
		return m.openSearch()
	case "f":
		m.nextSort()
	case "d", "delete":
		if m.pickCursor >= 0 && m.pickCursor < len(visible) {
			m.askDelete(visible[m.pickCursor], screenPick)
		}
	case "enter":
		if len(visible) == 0 {
			return m, nil
		}
		m.link = visible[m.pickCursor].Name
		m.busy = true
		m.status = "читаю тома с сайта..."
		return m, m.loadVolumes(m.link)
	}
	return m, nil
}

// newsReports lists the reports that have something new, in the order the sites answered. A title
// without news is not shown: the screen exists to pick what to download, not to read a status list.
func (m *Model) newsReports() []int {
	out := make([]int, 0, len(m.reports))
	for i, report := range m.reports {
		if report.HasNews() {
			out = append(out, i)
		}
	}
	return out
}

// needsUpdate reports whether the picked volumes include a file that already exists and lacks
// chapters, which is the only case where the append-or-rebuild question means anything.
func (m *Model) needsUpdate(labels []string) bool {
	recorded := m.app.State.Find(m.src.Name(), m.title.Slug)
	if recorded == nil {
		return false
	}
	wanted := make(map[string]bool, len(labels))
	for _, label := range labels {
		wanted[label] = true
	}
	volumes := make([]build.Volume, 0, len(labels))
	for _, volume := range m.volumes {
		if wanted[volume.Label] {
			volumes = append(volumes, volume)
		}
	}
	plan := *recorded
	plan.Layout = m.layout
	return m.app.NeedsUpdate(&plan, volumes, m.layout)
}

// refreshReport recomputes one title's news from the volumes that were just downloaded, so the
// list can be shown again without a second round of requests.
func (m *Model) refreshReport() {
	if m.src == nil || len(m.volumes) == 0 {
		return
	}
	recorded := m.app.State.Find(m.src.Name(), m.title.Slug)
	if recorded == nil {
		return
	}
	fresh := check.FromVolumes(m.src, *recorded, m.volumes)
	for i := range m.reports {
		if m.reports[i].Title.Source == recorded.Source && m.reports[i].Title.Slug == recorded.Slug {
			m.reports[i] = fresh
		}
	}
}

// keyCheck walks the titles that have new chapters: enter takes one to the download, r asks the
// sites again, esc leaves to the menu.
func (m *Model) keyCheck(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil
	}
	news := m.newsReports()
	switch key.String() {
	case "esc", "q":
		m.flow = ""
		m.status = ""
		m.screen = screenMenu
	case "up", "k":
		if m.newsCursor > 0 {
			m.newsCursor--
		}
	case "down", "j":
		if m.newsCursor < len(news)-1 {
			m.newsCursor++
		}
	case "r":
		m.busy = true
		return m, m.startCheck()
	case "enter":
		if len(news) == 0 {
			return m, nil
		}
		report := m.reports[news[m.newsCursor]]
		m.flow = "news"
		m.link = report.Title.Name
		m.preselect = report.NewsLabels()
		m.busy = true
		m.status = "читаю тома с сайта..."
		return m, m.loadVolumes(m.link)
	}
	return m, nil
}

// keyUpdate answers the only question a grown file asks: write the missing chapters into it, or
// build it again from scratch.
func (m *Model) keyUpdate(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.screen = screenFormat
	case "up", "k":
		if m.updatePick > 0 {
			m.updatePick--
		}
	case "down", "j":
		if m.updatePick < len(m.updates)-1 {
			m.updatePick++
		}
	case "enter":
		m.update = m.updates[m.updatePick]
		selected, chapters := m.pending()
		if len(selected) == 0 {
			m.screen = screenVolumes
			m.status = "всё выбранное уже скачано: отметь другие тома"
			return m, nil
		}
		m.resume = &retry{link: m.link, labels: selected, chapters: chapters, layout: m.layout, format: m.format, update: m.update}
		return m, m.startSelected(selected, chapters, m.layout, m.format, m.update)
	}
	return m, nil
}

// keyTitles walks the tracked titles and lets s change whether a title is finished. A finished
// title is skipped by the news check, so the key is also the way to bring one back. d asks what to
// delete, / searches the list, f changes the order.
func (m *Model) keyTitles(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.searching {
		return m.keySearch(key)
	}
	visible := m.viewedTitles()
	switch key.String() {
	case "esc", "q", "enter":
		if key.String() == "esc" && strings.TrimSpace(m.filter) != "" {
			m.filter = ""
			m.titleCursor = 0
			return m, nil
		}
		m.leaveList()
		m.screen = screenMenu
		m.status = ""
	case "up", "k":
		if m.titleCursor > 0 {
			m.titleCursor--
		}
	case "down", "j":
		if m.titleCursor < len(visible)-1 {
			m.titleCursor++
		}
	case "s":
		if m.titleCursor >= 0 && m.titleCursor < len(visible) {
			m.cycleStatus(visible[m.titleCursor])
		}
	case "/":
		return m.openSearch()
	case "f":
		m.nextSort()
	case "d", "delete":
		if m.titleCursor >= 0 && m.titleCursor < len(visible) {
			m.askDelete(visible[m.titleCursor], screenTitles)
		}
	}
	return m, nil
}

// sortMode is the order the title lists are shown in; f cycles through the names.
type sortMode int

const (
	sortByName sortMode = iota
	sortBySource
	sortByLocal
)

var sortTitles = [...]string{"имя", "источник", "с файлами"}

// deleteOptions is the question a delete key asks: the folder, the record, or both.
var deleteOptions = []string{
	"только локальные файлы и папку",
	"только из базы (state.json)",
	"и локально, и из базы",
}

var deleteKinds = []app.DeleteKind{app.DeleteFiles, app.DeleteRecord, app.DeleteBoth}

// startList opens a title list clean: no stale filter, no cursor from another list.
func (m *Model) startList() {
	m.filter = ""
	m.searching = false
	m.input.Blur()
	m.titleCursor, m.pickCursor = 0, 0
}

// leaveList closes a title list: the filter belongs to the list, not to the program.
func (m *Model) leaveList() {
	m.filter = ""
	m.searching = false
	m.input.Blur()
}

// listTitles is the unfiltered list of the current screen.
func (m *Model) listTitles() []state.Title {
	if m.screen == screenPick || (m.screen == screenDelete && m.deleteFrom == screenPick) {
		return m.pickTitles
	}
	return m.app.State.Titles
}

// viewedTitles is the active list after the search filter and the sort order. Sorting and
// filtering happen on a copy: state.json keeps its own order.
func (m *Model) viewedTitles() []state.Title {
	base := m.listTitles()
	needle := strings.ToLower(strings.TrimSpace(m.filter))
	out := make([]state.Title, 0, len(base))
	for _, title := range base {
		if needle != "" && !strings.Contains(strings.ToLower(title.Name), needle) {
			continue
		}
		out = append(out, title)
	}
	sort.SliceStable(out, func(i, j int) bool {
		left, right := out[i], out[j]
		if m.sortBy == sortBySource {
			ls := strings.ToLower(m.app.Registry.Label(left.Source))
			rs := strings.ToLower(m.app.Registry.Label(right.Source))
			if ls != rs {
				return ls < rs
			}
		}
		if m.sortBy == sortByLocal {
			ll, rl := m.hasLocalFiles(left), m.hasLocalFiles(right)
			if ll != rl {
				return ll
			}
		}
		ln, rn := strings.ToLower(left.Name), strings.ToLower(right.Name)
		if ln != rn {
			return ln < rn
		}
		return left.Slug < right.Slug
	})
	return out
}

// hasLocalFiles says whether at least one volume of the title is on the disk right now: "с файлами"
// answers what is actually here, not what state.json remembers.
func (m *Model) hasLocalFiles(title state.Title) bool {
	for _, volume := range title.Volumes {
		if m.app.Built(&title, volume.Label) {
			return true
		}
	}
	return false
}

// openSearch opens the search line over the current title list.
func (m *Model) openSearch() (tea.Model, tea.Cmd) {
	m.searching = true
	m.filter = ""
	m.input.SetValue("")
	m.input.Placeholder = "часть названия тайтла"
	m.input.Focus()
	m.titleCursor, m.pickCursor = 0, 0
	return m, textinput.Blink
}

// keySearch edits the search line: typing filters the list at once, enter keeps the filter and
// hands the arrows back to the list, esc drops it.
func (m *Model) keySearch(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.searching = false
		m.filter = ""
		m.input.Blur()
		m.titleCursor, m.pickCursor = 0, 0
		return m, nil
	case "enter":
		m.searching = false
		m.input.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(key)
	m.filter = m.input.Value()
	m.titleCursor, m.pickCursor = 0, 0
	return m, cmd
}

// nextSort goes имя → источник → с файлами → имя.
func (m *Model) nextSort() {
	m.sortBy = (m.sortBy + 1) % sortMode(len(sortTitles))
	m.titleCursor, m.pickCursor = 0, 0
}

// listInfo is the line over a title list: the sort order and the search line or the active filter.
func (m *Model) listInfo(width int) string {
	info := styleMuted.Render("сортировка: " + sortTitles[int(m.sortBy)%len(sortTitles)])
	if m.searching {
		return row(info, m.input.View(), width-4)
	}
	if strings.TrimSpace(m.filter) != "" {
		return info + styleMuted.Render(" · ") + styleAccent.Render(fit("поиск: "+m.filter, width-40))
	}
	return info
}

// askDelete shows the question over the current list.
func (m *Model) askDelete(title state.Title, from screen) {
	m.deleteTarget = title
	m.deleteFrom = from
	m.deletePick = 0
	m.screen = screenDelete
	m.status = ""
}

// keyDelete answers the delete question: enter does what the picked line says, esc goes back
// without touching anything.
func (m *Model) keyDelete(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.screen = m.deleteFrom
	case "up", "k":
		if m.deletePick > 0 {
			m.deletePick--
		}
	case "down", "j":
		if m.deletePick < len(deleteOptions)-1 {
			m.deletePick++
		}
	case "enter":
		kind := deleteKinds[m.deletePick]
		target := m.deleteTarget
		result, err := m.app.Delete(target, kind)
		m.screen = m.deleteFrom
		if err != nil {
			m.err = err
			m.status = ""
			return m, nil
		}
		m.err = nil
		m.status = deleteStatus(target, kind, result)
		// The picker keeps its own reference to the list, and a removed record shortens it: both
		// lists read the state again and the cursor is pulled back inside what is left.
		m.pickTitles = m.app.State.Titles
		m.clampCursor()
	}
	return m, nil
}

// clampCursor keeps the cursor of the current list inside the filtered titles.
func (m *Model) clampCursor() {
	last := len(m.viewedTitles()) - 1
	if last < 0 {
		last = 0
	}
	if m.screen == screenPick {
		if m.pickCursor > last {
			m.pickCursor = last
		}
		return
	}
	if m.titleCursor > last {
		m.titleCursor = last
	}
}

// deleteStatus says what the delete actually did, so a folder that was already moved to the server
// is not reported as removed.
func deleteStatus(title state.Title, kind app.DeleteKind, result app.DeleteResult) string {
	removed := func() bool { return result.FolderGone }
	switch kind {
	case app.DeleteFiles:
		if removed() {
			return "файлы «" + title.Name + "» удалены"
		}
		return "папки «" + title.Name + "» на диске нет"
	case app.DeleteRecord:
		if result.RecordGone {
			return "«" + title.Name + "» убрана из базы"
		}
		return "«" + title.Name + "» в базе не было"
	default:
		switch {
		case removed() && result.RecordGone:
			return "«" + title.Name + "» удалена: файлы, папка и запись в базе"
		case removed():
			return "файлы «" + title.Name + "» удалены, в базе её уже не было"
		case result.RecordGone:
			return "«" + title.Name + "» убрана из базы, папки на диске не было"
		default:
			return "удалять нечего: ни папки, ни записи"
		}
	}
}

// cycleStatus goes auto → finished → ongoing → auto for one title.
func (m *Model) cycleStatus(title state.Title) {
	switch {
	case title.Ended == nil:
		yes := true
		m.app.SetEnded(title.Source, title.Slug, &yes)
		m.status = title.Name + ": завершён, в проверке новых глав не участвует"
	case *title.Ended:
		no := false
		m.app.SetEnded(title.Source, title.Slug, &no)
		m.status = title.Name + ": выходит, проверяется"
	default:
		m.app.SetEnded(title.Source, title.Slug, nil)
		m.status = title.Name + ": статус со сайта"
	}
	_ = m.app.Save()
}

// keySync handles the sync screen: f fixes what it found, esc goes back.
func (m *Model) keySync(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc", "q", "enter":
		m.screen = screenMenu
		m.status = ""
	case "f":
		fixed := 0
		for i := range m.syncs {
			if m.syncs[i].HasWork() {
				m.app.Apply(m.syncs[i])
				fixed++
			}
		}
		if fixed > 0 {
			m.status = fmt.Sprintf("починил тайтлов: %d", fixed)
			m.busy = true
			return m, m.startSync()
		}
		m.status = "чинить нечего"
	}
	return m, nil
}

func (m *Model) keyCookies(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc", "q":
		m.screen = screenMenu
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.cookies)-1 {
			m.cursor++
		}
	case "d":
		if len(m.cookies) > 0 {
			name := m.cookies[m.cursor].Name
			if err := m.app.ClearCookie(name); err != nil {
				m.err = err
				break
			}
			m.cookies = m.app.Cookies()
			m.status = "куки " + m.app.Registry.Label(name) + " удалены"
			for _, info := range m.cookies {
				if info.Name == name && info.Cookies > 0 {
					m.status = "файл источника удалён, но куки " + info.Label + " ещё берутся из других файлов папки"
				}
			}
		}
	case "enter":
		if len(m.cookies) > 0 {
			name := m.cookies[m.cursor].Name
			m.inputFor = name
			cmd := m.openCookieField("вставь строку Cookie: ***; ...")
			m.screen = screenCookieInput
			return m, cmd
		}
	}
	return m, nil
}

// openCookieFix asks for a fresh Cookie header of the source that refused the request.
func (m *Model) openCookieFix() (tea.Cmd, bool) {
	name := m.cookieSource()
	if name == "" {
		return nil, false
	}
	m.fixCookie = true
	m.inputFor = name
	cmd := m.openCookieField("вставь строку Cookie с " + m.app.Registry.Host(name) + ": ***; ...")
	m.screen = screenCookieInput
	m.status = "нужны свежие куки " + m.app.Registry.Label(name)
	return cmd, true
}

// cookieSource is the source of the request that failed: the opened title, the link being read, or
// the host the link belongs to.
func (m *Model) cookieSource() string {
	if m.src != nil {
		return m.src.Name()
	}
	if m.link != "" {
		if src, _, err := m.app.Registry.Resolve(m.link); err == nil {
			return src.Name()
		}
	}
	return ""
}

// retryAfterCookie restarts whatever the failed request was: the same download, the same title card
// or the same volume list.
func (m *Model) retryAfterCookie() tea.Cmd {
	if m.resume != nil {
		return m.startSelected(m.resume.labels, m.resume.chapters, m.resume.layout, m.resume.format, m.resume.update)
	}
	if m.link == "" {
		return nil
	}
	m.busy = true
	if m.flow == "add" {
		m.status = "читаю тайтл..."
		return m.addTitle(m.link)
	}
	m.status = "читаю тома с сайта..."
	return m.loadVolumes(m.link)
}

// ── commands ────────────────────────────────────────────────────────────────────────────────────

func (m *Model) wait() tea.Cmd {
	channel := m.channel
	return func() tea.Msg {
		if channel == nil {
			return nil
		}
		return <-channel
	}
}

// logTick refreshes the log pane from the sink while the download runs.
func (m *Model) logTick() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(time.Time) tea.Msg { return logTickMsg{} })
}

func (m *Model) loadVolumes(link string) tea.Cmd {
	a := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		src, title, volumes, err := a.PlanFor(ctx, link)
		return volumesMsg{src: src, title: title, volumes: volumes, err: err}
	}
}

// addTitle records the title card in state.json without downloading anything.
func (m *Model) addTitle(link string) tea.Cmd {
	a := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		info, err := a.Add(ctx, link)
		return addedMsg{info: info, err: err}
	}
}

// startDownload builds the selected volumes with the layout and the format the user picked.
func (m *Model) startDownload(labels []string, layout, format, update string) tea.Cmd {
	a := m.app
	link := m.link

	channel := make(chan tea.Msg, 512)
	m.channel = channel
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel

	opts := app.DownloadOptions{
		Link:    link,
		Volumes: labels,
		Layout:  layout,
		Format:  format,
		Update:  update,
		Progress: func(format_ string, args ...any) {
			line := fmt.Sprintf(format_, args...)
			select {
			case channel <- chapterMsg{text: chapterText(line)}:
			default:
			}
		},
		OnChapter: func(done, total int) {
			select {
			case channel <- chapterMsg{done: done, total: total}:
			default:
			}
		},
		OnBytes: func(bytes int) {
			select {
			case channel <- bytesMsg{bytes: bytes}:
			default:
			}
		},
		OnUnit: func(index, total int, volume build.Volume) {
			select {
			case channel <- unitMsg{index: index, total: total, label: build.Display(volume), chapters: len(volume.Chapters)}:
			default:
			}
		},
		OnVolume: func(done, total int, result pipeline.Result) {
			select {
			case channel <- fileMsg{done: done, total: total, result: result}:
			default:
			}
		},
	}

	go func() {
		started := time.Now()
		results, err := a.Download(ctx, opts)
		cancel()
		channel <- downloadMsg{results: results, err: err, dur: time.Since(started)}
	}()
	return m.wait()
}

// chapterText drops the "[3/26] " counter the builder puts in front of the chapter title.
func chapterText(line string) string {
	if strings.HasPrefix(line, "[") {
		if end := strings.Index(line, "] "); end > 0 {
			return strings.TrimSpace(line[end+2:])
		}
	}
	return strings.TrimSpace(line)
}

func (m *Model) startCheck() tea.Cmd {
	a := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		reports := a.Reports(ctx)
		for i := range reports {
			if reports[i].Err == nil {
				if recorded := a.State.Find(reports[i].Title.Source, reports[i].Title.Slug); recorded != nil {
					recorded.CheckedAt = time.Now().UTC().Format(time.RFC3339)
				}
			}
		}
		_ = a.Save()
		return checkMsg{reports: reports}
	}
}

// startSync compares the site, the state file and the disk for every title.
func (m *Model) startSync() tea.Cmd {
	a := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		return syncMsg{reports: a.Sync(ctx)}
	}
}

func (m *Model) saveCookie(name string, body []byte) tea.Cmd {
	a := m.app
	return func() tea.Msg {
		count, err := a.SetCookie(name, body)
		return cookieSavedMsg{name: name, count: count, err: err}
	}
}

// ── layout helpers ─────────────────────────────────────────────────────────────────────────────

// size is the usable area: one column less than the terminal, otherwise the right border wraps.
func (m *Model) size() (int, int) {
	width, height := m.width, m.height
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}
	width--
	if width < 30 {
		width = 30
	}
	if height < 10 {
		height = 10
	}
	return width, height
}

// panel draws a framed box the way btop does: rounded corners, the title sitting in the top border.
func panel(title, body string, width, height int) string {
	if width < 12 {
		width = 12
	}
	inner := width - 2
	content := inner - 2

	head := "─"
	if title != "" {
		head = "─ " + title + " "
	}
	if ansi.StringWidth(head) > inner-1 {
		head = ansi.Truncate(head, inner-1, "…")
	}
	var out strings.Builder
	out.WriteString(styleBorder.Render("╭"))
	styled := styleBorder.Render(head)
	if title != "" && ansi.StringWidth(head) <= inner-1 {
		styled = styleBorder.Render("─ ") + styleTitle.Render(title) + styleBorder.Render(" ")
	}
	out.WriteString(styled)
	out.WriteString(styleBorder.Render(strings.Repeat("─", max(0, inner-ansi.StringWidth(styled)))))
	out.WriteString(styleBorder.Render("╮"))
	out.WriteString("\n")

	lines := strings.Split(body, "\n")
	if height > 0 {
		limit := height - 2
		if limit < 0 {
			limit = 0
		}
		if len(lines) > limit {
			lines = lines[:limit]
		}
		for len(lines) < limit {
			lines = append(lines, "")
		}
	}
	for _, line := range lines {
		out.WriteString(styleBorder.Render("│") + " " + cell(line, content) + " " + styleBorder.Render("│") + "\n")
	}
	out.WriteString(styleBorder.Render("╰" + strings.Repeat("─", inner) + "╯"))
	return out.String()
}

// cell pads a line to the width, cutting it short when it does not fit.
func cell(line string, width int) string {
	if width <= 0 {
		return ""
	}
	size := ansi.StringWidth(line)
	if size > width {
		return ansi.Truncate(line, width, "…")
	}
	return line + strings.Repeat(" ", width-size)
}

// fit cuts a line to the width without padding it.
func fit(line string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(line) <= width {
		return line
	}
	return ansi.Truncate(line, width, "…")
}

// row puts a label on the left and a value on the right, both inside the width.
func row(left, right string, width int) string {
	right = fit(right, width/2)
	gap := width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 {
		return fit(left, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

// ── view ──────────────────────────────────────────────────────────────────────────────────────

func (m *Model) View() string {
	width, height := m.size()
	parts := []string{m.headerPanel(width)} // three lines
	used := 3

	if m.err != nil {
		// The message wraps instead of ending in an ellipsis: the half it dropped was the half
		// saying what to do, and the panel grows to whatever the text needs.
		body := m.errorLines(width, height-3-1-4)
		parts = append(parts, panel("ошибка", strings.Join(body, "\n"), width, len(body)+2))
		used += len(body) + 2
	}
	foot := m.footer()
	if foot != "" {
		used++
	}
	bodyHeight := height - used
	if bodyHeight < 4 {
		bodyHeight = 4
	}
	parts = append(parts, m.body(width, bodyHeight))
	if foot != "" {
		parts = append(parts, fit(foot, width))
	}
	return strings.Join(parts, "\n")
}

// errorLines is the red block under the header: the wrapped message, the hint of what to press next,
// and never more lines than leave the body at least four rows.
func (m *Model) errorLines(width, room int) []string {
	inner := width - 6
	if inner < 8 {
		inner = 8
	}
	wrapped := wrapText(m.err.Error(), inner)
	if room > 1 && len(wrapped) > room {
		wrapped = append(wrapped[:room-1], styleMuted.Render("…"))
	}
	out := make([]string, 0, len(wrapped))
	for _, line := range wrapped {
		if strings.TrimSpace(line) == "" {
			out = append(out, "")
			continue
		}
		out = append(out, styleErr.Render(line))
	}
	// The hint wraps too, and when it cannot fit whole it is dropped: the footer says the same, and a
	// cut-off hint in the red block is the very thing this block stopped doing.
	if hint := wrapText(m.errorHint(), inner); len(hint) > 0 && (room <= 0 || len(out)+len(hint) <= room) {
		for _, line := range hint {
			if strings.TrimSpace(line) == "" {
				continue
			}
			out = append(out, styleWarn.Render(line))
		}
	}
	return out
}

// errorHint is what the user can do about the message above: a refused request has a field to paste
// fresh cookies into, everything else just goes back.
func (m *Model) errorHint() string {
	src := m.cookieSource()
	if errors.Is(m.err, source.ErrCredentials) && src != "" {
		return "enter - вставить свежие куки " + m.app.Registry.Label(src) + " и повторить"
	}
	return ""
}

// wrapText breaks a message into lines that fit the width, words first, keeping its own line breaks.
func wrapText(text string, width int) []string {
	var out []string
	for _, paragraph := range strings.Split(text, "\n") {
		words := strings.Fields(paragraph)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := ""
		for _, word := range words {
			switch {
			case line == "":
				line = word
			case ansi.StringWidth(line)+1+ansi.StringWidth(word) <= width:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
			for ansi.StringWidth(line) > width {
				cut := cutWidth(line, width)
				if cut == "" {
					cut = string([]rune(line)[:1])
				}
				out = append(out, cut)
				line = strings.TrimSpace(strings.TrimPrefix(line, cut))
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// cutWidth is the longest prefix of the line that fits the width.
func cutWidth(line string, width int) string {
	var out strings.Builder
	used := 0
	for _, r := range line {
		step := ansi.StringWidth(string(r))
		if used+step > width {
			break
		}
		out.WriteRune(r)
		used += step
	}
	return out.String()
}

func (m *Model) headerPanel(width int) string {
	left := styleTitle.Render("yomibako") + styleMuted.Render(" · "+m.screenTitle())
	right := styleHelp.Render(m.home)
	return panel("", row(left, right, width-4), width, 3)
}

func (m *Model) screenTitle() string {
	if m.screen == screenProgress {
		return m.title.Title
	}
	names := map[screen]string{
		screenMenu:        "меню",
		screenURL:         "добавить тайтл",
		screenVolumes:     "тома",
		screenDone:        "готово",
		screenTitles:      "мои тайтлы",
		screenCheck:       "новые главы",
		screenCookies:     "куки",
		screenCookieInput: "куки",
		screenInfo:        "папка проекта",
		screenAdded:       "карточка",
		screenLayout:      "раскладка",
		screenFormat:      "формат",
		screenSync:        "синхронизация",
		screenPick:        "выбор тайтла",
		screenUpdate:      "обновление файла",
		screenDelete:      "удаление",
	}
	return names[m.screen]
}

func (m *Model) footer() string {
	hints := map[screen]string{
		screenMenu:        "↑↓ выбор · enter открыть · q выход",
		screenURL:         "enter прочитать · esc назад",
		screenVolumes:     "пробел отметить · a все · n новое · enter дальше · esc назад",
		screenLayout:      "enter дальше · esc к томам",
		screenFormat:      "enter скачать · esc к раскладке",
		screenProgress:    "esc остановить · ctrl+c выйти",
		screenDone:        "enter к новым главам · esc в меню",
		screenTitles:      "↑↓ выбор · / поиск · f сортировка · s статус · d удалить · esc в меню",
		screenCheck:       "enter скачать · r проверить снова · esc в меню",
		screenUpdate:      "enter дальше · esc к формату",
		screenSync:        "f починить · esc в меню",
		screenCookies:     "enter вставить строку Cookie · d удалить · esc в меню",
		screenCookieInput: "enter сохранить · esc отмена",
		screenInfo:        "esc в меню",
		screenAdded:       "enter в меню · скачать: «Скачать тайтл»",
		screenPick:        "↑↓ выбор · enter скачать · / поиск · f сортировка · d удалить · esc в меню",
		screenDelete:      "↑↓ выбор · enter выполнить · esc назад",
	}
	hint := hints[m.screen]
	if m.err != nil && errors.Is(m.err, source.ErrCredentials) && m.cookieSource() != "" && m.screen != screenCookieInput {
		hint = "enter вставить свежие куки и повторить · esc в меню"
	}
	if m.status != "" {
		if hint != "" {
			hint = m.status + " · " + hint
		} else {
			hint = m.status
		}
	}
	return styleHelp.Render(hint)
}

func (m *Model) body(width, height int) string {
	switch m.screen {
	case screenMenu:
		return m.viewMenu(width, height)
	case screenURL:
		return m.viewURL(width, height)
	case screenVolumes:
		return m.viewVolumes(width, height)
	case screenProgress:
		return m.viewProgress(width, height)
	case screenDone:
		return m.viewDone(width, height)
	case screenTitles:
		return m.viewTitles(width, height)
	case screenCheck:
		return m.viewCheck(width, height)
	case screenCookies:
		return m.viewCookies(width, height)
	case screenCookieInput:
		return m.viewCookieInput(width, height)
	case screenInfo:
		return m.viewInfo(width, height)
	case screenAdded:
		return m.viewAdded(width, height)
	case screenLayout:
		return m.viewLayout(width, height)
	case screenFormat:
		return m.viewFormat(width, height)
	case screenSync:
		return m.viewSync(width, height)
	case screenPick:
		return m.viewPick(width, height)
	case screenUpdate:
		return m.viewUpdate(width, height)
	case screenDelete:
		return m.viewDelete(width, height)
	}
	return ""
}

// listCount is how many list rows fit into a panel of the given height, with the lines above the
// list and the "… ещё N" line taken into account.
func listCount(height, above int) int {
	count := height - 2 - above
	if count < 1 {
		count = 1
	}
	return count
}

func (m *Model) viewMenu(width, height int) string {
	wide := width >= 78
	lines := make([]string, 0, len(m.menuItems))
	for i, item := range m.menuItems {
		title := pad(item.title, 22)
		if i == m.cursor {
			line := styleAccent.Render("▸") + stylePick.Render(" "+title+" ")
			if wide && item.hint != "" {
				line += " " + styleHelp.Render(fit(item.hint, width-34))
			}
			lines = append(lines, line)
			continue
		}
		line := "  " + title
		if wide && item.hint != "" {
			line += styleHelp.Render(fit(item.hint, width-28))
		}
		lines = append(lines, line)
	}

	boxHeight := len(lines) + 2
	if boxHeight > height {
		boxHeight = height
	}
	if height-boxHeight > 3 {
		// The rest of the screen is the project summary, btop keeps such boxes at the bottom.
		stats := m.stats()
		return panel("меню", strings.Join(lines, "\n"), width, boxHeight) + "\n" +
			panel("проект", stats, width, height-boxHeight-1)
	}
	return panel("меню", strings.Join(lines, "\n"), width, boxHeight)
}

func (m *Model) stats() string {
	width := m.width - 6
	lines := []string{
		styleMuted.Render(pad("папка", 10)) + fit(m.home, width-10),
		styleMuted.Render(pad("state", 10)) + fit(m.app.Config.StatePath(), width-10),
		"",
		styleMuted.Render(pad("тайтлов", 10)) + fmt.Sprintf("%d", len(m.app.State.Titles)),
		styleMuted.Render(pad("файлов", 10)) + fmt.Sprintf("%d", totalVolumes(m.app)),
	}
	return strings.Join(lines, "\n")
}

func (m *Model) viewURL(width, height int) string {
	body := m.input.View()
	if m.busy {
		body = m.spinner.View() + " " + m.status
	}
	return panel("ссылка на тайтл", body, width, 5)
}

func (m *Model) viewVolumes(width, height int) string {
	recorded := m.app.State.Find(m.src.Name(), m.title.Slug)
	head := []string{
		row(styleAccent.Render(fit(m.title.Title, width-30)), m.app.Registry.Label(m.src.Name()), width-4),
		styleMuted.Render(fmt.Sprintf("томов: %d, глав: %d", len(m.volumes), countChapters(m.volumes))),
		"",
	}

	capacity := listCount(height, len(head)+1)
	start := 0
	if m.pick >= capacity {
		start = m.pick - capacity + 1
	}
	lines := head
	for i := start; i < len(m.volumes) && i < start+capacity; i++ {
		volume := m.volumes[i]
		mark := styleMuted.Render("[ ]")
		if m.chosen[volume.Label] {
			mark = styleOK.Render("[x]")
		}
		line := " " + mark + " " + pad(build.VolumeTitle(volume.Label), 10) + fmt.Sprintf("%4d глав", len(volume.Chapters))
		if recorded != nil {
			if known, ok := recorded.Volume(volume.Label); ok {
				if m.app.Built(recorded, volume.Label) {
					line += styleOK.Render(fmt.Sprintf("  скачан (%d)", known.Chapters))
				} else {
					line += styleWarn.Render(fmt.Sprintf("  в базе, файла нет (%d)", known.Chapters))
				}
			}
		}
		if i == m.pick {
			line = stylePick.Render(pad(line, width-6))
		}
		lines = append(lines, line)
	}

	selected := 0
	for _, on := range m.chosen {
		if on {
			selected++
		}
	}
	if selected > 0 {
		lines = append(lines, "", styleOK.Render(fmt.Sprintf("выбрано томов: %d", selected)))
	}
	return panel("тома", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewProgress(width, height int) string {
	done := m.chaptersDone + m.chapters
	head := []string{}

	kind := "том"
	if m.layout == build.LayoutChapters || m.layout == build.LayoutVolumeChapters {
		kind = "файл"
	}
	unit := fmt.Sprintf("%s %d из %d", kind, max(m.unitIndex, 1), max(m.totalUnits, 1))
	if m.unitLabel != "" {
		unit += styleMuted.Render(" · " + m.unitLabel)
	}
	head = append(head, styleAccent.Render(unit))

	barWidth := width - 26
	if barWidth < 12 {
		barWidth = 12
	}
	bar := progressBar(m.chapters, m.allChapters, barWidth)
	head = append(head, bar+fmt.Sprintf("  %d/%d глав", m.chapters, m.allChapters))

	summary := fmt.Sprintf("всего: %d/%d глав · файлов: %d/%d", done, m.totalChaps, len(m.results), m.totalUnits)
	head = append(head, summary)

	speed := "скорость: считаю..."
	if rate := m.speed(); rate > 0 {
		speed = fmt.Sprintf("скорость: %s/с · %.1f глав/мин", pipeline.HumanSize(int(m.byteRate())), rate)
		if eta, ok := m.eta(); ok {
			speed += fmt.Sprintf(" · осталось ~%s", humanDuration(eta))
		}
	}
	head = append(head, speed)

	current := "сейчас: —"
	if m.currentText != "" {
		current = "сейчас: " + fit(m.currentText, width-14)
	}
	head = append(head, styleMuted.Render(current))

	boxHeight := len(head) + 2
	if boxHeight > height {
		boxHeight = height
		return panel("скачивание", strings.Join(head, "\n"), width, boxHeight)
	}
	logHeight := height - boxHeight
	if logHeight < 3 {
		return panel("скачивание", strings.Join(head, "\n"), width, boxHeight)
	}

	lines := m.logLines
	if len(lines) > logHeight-2 {
		lines = lines[len(lines)-(logHeight-2):]
	}
	pane := make([]string, 0, len(lines))
	for _, line := range lines {
		style := styleMuted
		switch {
		case strings.Contains(line, "[ERROR]"):
			style = styleErr
		case strings.Contains(line, "[WARN]"):
			style = styleWarn
		case strings.Contains(line, "готово"):
			style = styleOK
		}
		pane = append(pane, style.Render(line))
	}
	return panel("скачивание", strings.Join(head, "\n"), width, boxHeight) + "\n" +
		panel("лог", strings.Join(pane, "\n"), width, logHeight)
}

func (m *Model) viewDone(width, height int) string {
	lines := []string{}
	if len(m.results) > 0 {
		lines = append(lines, styleOK.Render("готово")+styleMuted.Render(fmt.Sprintf(" · %d файлов · %s",
			len(m.results), m.dur.Round(time.Second))), "")
		limit := listCount(height, len(lines)+2)
		for i, result := range m.results {
			if i >= limit {
				lines = append(lines, styleMuted.Render(fmt.Sprintf("… и ещё %d", len(m.results)-limit)))
				break
			}
			lines = append(lines, pad(build.VolumeTitle(result.Label), 14)+
				fmt.Sprintf("%4d глав  %8s", result.Chapters, pipeline.HumanSize(result.Size)))
		}
		lines = append(lines, "", styleMuted.Render(m.app.Config.OutPath()))
	}
	if len(lines) == 0 {
		if m.err != nil {
			lines = append(lines, styleMuted.Render("файлов не собрано"), "")
		} else {
			lines = append(lines, styleMuted.Render("ничего не скачано"))
		}
	}
	return panel("готово", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewTitles(width, height int) string {
	head := []string{
		row(styleMuted.Render("папка"), m.app.Config.OutPath(), width-4),
		row(styleMuted.Render("state"), m.app.Config.StatePath(), width-4),
		m.listInfo(width),
	}
	if len(m.app.State.Titles) == 0 {
		head = append(head, styleMuted.Render("пока ничего не скачано"))
		return panel("мои тайтлы", strings.Join(head, "\n"), width, height)
	}
	visible := m.viewedTitles()
	if len(visible) == 0 {
		head = append(head, styleMuted.Render(fit("ничего не найдено по «"+m.filter+"»", width-6)))
		return panel("мои тайтлы", strings.Join(head, "\n"), width, height)
	}
	cursor := m.titleCursor
	if cursor > len(visible)-1 {
		cursor = len(visible) - 1
	}

	const statusWidth = 26
	nameWidth := width - 34 - statusWidth
	if nameWidth < 16 {
		nameWidth = 16
	}
	rows := []string{styleMuted.Render(pad("ТАЙТЛ", nameWidth) + pad("ИСТОЧНИК", 12) + pad("ФАЙЛОВ", 8) + pad("ГЛАВ", 6) + "СТАТУС")}
	capacity := listCount(height, len(head)+1)
	start := 0
	if cursor >= capacity {
		start = cursor - capacity + 1
	}
	for i := start; i < len(visible) && i < start+capacity; i++ {
		title := visible[i]
		chapters := 0
		for _, volume := range title.Volumes {
			chapters += volume.Chapters
		}
		line := pad(fit(title.Name, nameWidth-2), nameWidth) +
			pad(m.app.Registry.Label(title.Source), 12) +
			pad(fmt.Sprintf("%d", len(title.Volumes)), 8) +
			pad(fmt.Sprintf("%d", chapters), 6) +
			fit(check.StatusText(title), statusWidth)
		if i == cursor {
			line = stylePick.Render(" " + fit(line, width-6) + " ")
		}
		rows = append(rows, line)
	}
	if len(visible) > capacity {
		rows = append(rows, styleMuted.Render(fmt.Sprintf("… и ещё %d", len(visible)-capacity)))
	}
	return panel("мои тайтлы", strings.Join(append(head, rows...), "\n"), width, height)
}

func (m *Model) viewCheck(width, height int) string {
	if m.busy {
		return panel("новые главы", m.spinner.View()+" спрашиваю сайты по записям в state.json...", width, 3)
	}
	if len(m.reports) == 0 {
		return panel("новые главы", styleMuted.Render("проверять нечего: сначала что-нибудь скачай"), width, 3)
	}
	news := m.newsReports()
	errors, skipped := 0, 0
	for _, report := range m.reports {
		if report.Err != nil {
			errors++
		}
		if report.Skipped != "" {
			skipped++
		}
	}
	if len(news) == 0 {
		line := "новых глав нет"
		if skipped > 0 {
			line += fmt.Sprintf(" · завершённых пропущено: %d", skipped)
		}
		if errors > 0 {
			line += fmt.Sprintf(" · ошибок: %d", errors)
		}
		return panel("новые главы", styleMuted.Render(line), width, 3)
	}

	// Each title takes two lines, so the room for titles is half of what a plain list would get.
	capacity := listCount(height, 4) / 2
	if capacity < 1 {
		capacity = 1
	}
	start := 0
	if m.newsCursor >= capacity {
		start = m.newsCursor - capacity + 1
	}
	lines := []string{}
	for i := start; i < len(news) && i < start+capacity; i++ {
		report := m.reports[news[i]]
		if i == m.newsCursor {
			lines = append(lines,
				styleAccent.Render("▸")+stylePick.Render(" "+fit(report.Title.Name, width-8)+" "),
				"  "+styleMuted.Render(fit(report.Summary(), width-8)))
			continue
		}
		lines = append(lines, styleOK.Render("● ")+fit(report.Title.Name, width-8),
			"  "+styleMuted.Render(fit(report.Summary(), width-8)))
	}
	footer := fmt.Sprintf("с новым: %d из %d", len(news), len(m.reports)-skipped)
	if skipped > 0 {
		footer += fmt.Sprintf(" · завершённых пропущено: %d", skipped)
	}
	if errors > 0 {
		footer += fmt.Sprintf(" · ошибок: %d", errors)
	}
	lines = append(lines, "", styleMuted.Render(fit(footer, width-6)))
	return panel("новые главы", strings.Join(lines, "\n"), width, height)
}

// viewUpdate is the append-or-rebuild question: two ways to get the new chapters into a file that
// already exists.
func (m *Model) viewUpdate(width, height int) string {
	lines := []string{
		styleAccent.Render(fit(m.title.Title, width-30)) +
			styleMuted.Render(" · "+build.LayoutTitle(m.layout)+" · "+build.FormatTitle(m.format)),
		"", "файл уже есть, что делать с новыми главами?", "",
	}
	for i, mode := range m.updates {
		label, hint := "дописать в существующий файл", "качаются только недостающие главы"
		if mode == app.UpdateRebuild {
			label, hint = "пересобрать файл целиком", "все главы тома скачаются заново"
		}
		line := "  " + label + "  " + styleMuted.Render(hint)
		if i == m.updatePick {
			line = styleAccent.Render("▸") + stylePick.Render(" "+label+" ") + "  " + styleMuted.Render(hint)
		}
		lines = append(lines, line)
	}
	return panel("обновление файла", strings.Join(lines, "\n"), width, height)
}

// viewDelete is the delete question: the title on top, three answers under it, the cursor on the
// first. Enter does what the line says right away, esc leaves everything as it was.
func (m *Model) viewDelete(width, height int) string {
	lines := []string{
		styleAccent.Render(fit(m.deleteTarget.Name, width-6)),
		styleMuted.Render(fit(m.app.Registry.Label(m.deleteTarget.Source)+" · "+m.deleteTarget.Slug, width-6)),
		"",
		fit("удалить «"+m.deleteTarget.Name+"»?", width-6),
		"",
	}
	hints := []string{
		m.app.DeleteFolder(m.deleteTarget),
		"запись в state.json, файлы на диске останутся",
		"папка и запись в state.json",
	}
	for i, label := range deleteOptions {
		line := "  " + label
		if i == m.deletePick {
			line = styleAccent.Render("▸") + stylePick.Render(" "+label+" ") + styleMuted.Render("  "+hints[i])
		}
		lines = append(lines, line)
	}
	return panel("удаление", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewAdded(width, height int) string {
	info := m.added
	lines := []string{styleAccent.Render(fit(info.Title.Title, width-6))}
	if len(info.Title.Authors) > 0 {
		lines = append(lines, styleMuted.Render(fit("автор: "+strings.Join(info.Title.Authors, ", "), width-6)))
	}
	meta := m.app.Registry.Label(info.SourceName) + " · " + string(info.Kind)
	if info.Title.Status != "" {
		meta += " · " + info.Title.Status
	}
	lines = append(lines, styleMuted.Render(meta), "")

	chapters := 0
	for _, volume := range info.Volumes {
		chapters += len(volume.Chapters)
	}
	lines = append(lines, fmt.Sprintf("томов: %d, глав: %d", len(info.Volumes), chapters), "")
	capacity := listCount(height, len(lines))
	for i, volume := range info.Volumes {
		if i >= capacity {
			lines = append(lines, styleMuted.Render(fmt.Sprintf("… и ещё %d томов", len(info.Volumes)-i)))
			break
		}
		lines = append(lines, "  "+pad(build.VolumeTitle(volume.Label), 10)+fmt.Sprintf("%d глав", len(volume.Chapters)))
	}
	if info.Known > 0 {
		lines = append(lines, "", styleMuted.Render(fmt.Sprintf("в state.json уже записано файлов: %d", info.Known)))
	}
	lines = append(lines, "", styleOK.Render("записано в state.json"))
	return panel("карточка", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewLayout(width, height int) string {
	lines := []string{styleAccent.Render(fit(m.title.Title, width-6)), "", "как сохранять?", ""}
	for i, layout := range m.layouts {
		line := "  " + build.LayoutTitle(layout)
		if i == m.layoutPick {
			line = styleAccent.Render("▸") + stylePick.Render(" "+build.LayoutTitle(layout)+" ")
		}
		lines = append(lines, line)
	}
	return panel("раскладка", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewFormat(width, height int) string {
	lines := []string{
		styleAccent.Render(fit(m.title.Title, width-30)) + styleMuted.Render(" · "+build.LayoutTitle(m.layout)),
		"", "в каком формате?", "",
	}
	for i, format := range m.formats {
		line := "  " + build.FormatTitle(format)
		if i == m.formatPick {
			line = styleAccent.Render("▸") + stylePick.Render(" "+build.FormatTitle(format)+" ")
		}
		lines = append(lines, line)
	}
	return panel("формат", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewPick(width, height int) string {
	visible := m.viewedTitles()
	lines := []string{m.listInfo(width)}
	if len(visible) == 0 {
		message := "пока нечего скачивать: список пуст"
		if strings.TrimSpace(m.filter) != "" {
			message = "ничего не найдено по «" + m.filter + "»"
		}
		lines = append(lines, styleMuted.Render(fit(message, width-6)))
		return panel("что скачать?", strings.Join(lines, "\n"), width, height)
	}
	cursor := m.pickCursor
	if cursor > len(visible)-1 {
		cursor = len(visible) - 1
	}
	capacity := listCount(height, 3)
	start := 0
	if cursor >= capacity {
		start = cursor - capacity + 1
	}
	for i := start; i < len(visible) && i < start+capacity; i++ {
		title := visible[i]
		line := fit(title.Name, width-34) + " " + styleMuted.Render(m.app.Registry.Label(title.Source))
		if count := len(title.Volumes); count > 0 {
			line += styleMuted.Render(fmt.Sprintf("  в базе: %d", count))
		} else {
			line += styleMuted.Render("  ещё не качался")
		}
		if i == cursor {
			line = stylePick.Render(" " + fit(line, width-6) + " ")
		}
		lines = append(lines, line)
	}
	return panel("что скачать?", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewSync(width, height int) string {
	if m.busy {
		return panel("синхронизация", m.spinner.View()+" сверяю сайт, state.json и файлы на диске...", width, 3)
	}
	if len(m.syncs) == 0 {
		return panel("синхронизация", styleMuted.Render("сверять нечего: сначала добавь тайтл"), width, 3)
	}
	lines := []string{}
	broken := 0
	for _, report := range m.syncs {
		name := fit(report.Title.Name, width-10)
		if report.Clean() {
			lines = append(lines, styleOK.Render("✓ ")+name)
			continue
		}
		broken++
		lines = append(lines, styleWarn.Render("! ")+name)
		if report.Err != nil {
			lines = append(lines, styleMuted.Render("   сайт недоступен: "+fit(report.Err.Error(), width-24)))
		}
		lines = append(lines, styleMuted.Render(fmt.Sprintf("   сайт: %d томов · база: %d файлов · диск: %d из %d",
			len(report.Site), report.Recorded, report.OnDisk, report.Recorded)))
		if len(report.Missing) > 0 {
			lines = append(lines, styleMuted.Render(fmt.Sprintf("   локально нет: %d файлов (база считает скачанными)", len(report.Missing))))
		}
		if len(report.Adoptable) > 0 {
			lines = append(lines, styleMuted.Render(fmt.Sprintf("   на диске, но не в базе: %d файлов", len(report.Adoptable))))
		}
		if len(report.New) > 0 {
			lines = append(lines, styleMuted.Render(fmt.Sprintf("   новых томов на сайте: %d", len(report.New))))
		}
		if len(report.Grown) > 0 {
			lines = append(lines, styleMuted.Render(fmt.Sprintf("   выросших томов: %d", len(report.Grown))))
		}
	}
	lines = append(lines, "", styleMuted.Render(fmt.Sprintf("тайтлов: %d, расходятся: %d", len(m.syncs), broken)))
	return panel("синхронизация", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewInfo(width, height int) string {
	rows := [][2]string{
		{"папка проекта", m.app.Config.ProjectDir},
		{"конфиг", m.app.Config.ConfigPath()},
		{"state.json", m.app.Config.StatePath()},
		{"куки", m.app.Config.CookiesPath()},
		{"книги", m.app.Config.OutPath()},
	}
	lines := make([]string, 0, len(rows)+2)
	for _, item := range rows {
		lines = append(lines, styleMuted.Render(pad(item[0], 14))+" "+fit(item[1], width-20))
	}
	lines = append(lines, "", styleHelp.Render("state.json правится руками: том считается скачанным по записи в нём"))
	return panel("папка проекта", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewCookies(width, height int) string {
	lines := []string{}
	for i, info := range m.cookies {
		line := pad(info.Label, 10) + pad(info.Host, 18) + " "
		if info.Cookies > 0 {
			line += styleOK.Render(fmt.Sprintf("%d шт", info.Cookies))
		} else {
			line += styleWarn.Render("нет")
		}
		if i == m.cursor {
			line = stylePick.Render(" " + fit(line, width-6) + " ")
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", styleMuted.Render("файлы: "+m.app.Config.CookiesPath()))
	return panel("куки по источникам", strings.Join(lines, "\n"), width, height)
}

func (m *Model) viewCookieInput(width, height int) string {
	title := fmt.Sprintf("куки для %s (%s)", m.app.Registry.Label(m.inputFor), m.app.Registry.Host(m.inputFor))
	room := height - 6
	if room < 3 {
		room = 3
	}
	if room > 12 {
		room = 12
	}
	m.area.SetWidth(width - 8)
	m.area.SetHeight(room)
	lines := []string{
		strings.TrimRight(m.area.View(), "\n"), "",
		styleMuted.Render("строка из DevTools: значение заголовка Cookie или сам заголовок"),
		styleMuted.Render("можно вставить и cookies.txt из экспорта браузера"),
	}
	if m.fixCookie {
		lines = append(lines, "", styleWarn.Render("старые куки с теми же именами заменятся, остальные в файле останутся"))
	}
	return panel(title, strings.Join(lines, "\n"), width, len(lines)+2)
}

// ── helpers ───────────────────────────────────────────────────────────────────────────────────

// speed is chapters per minute, averaged over the whole run: an average does not jump around the
// way a per-second rate does, and the numbers stay honest for the estimate.
func (m *Model) speed() float64 {
	if m.startedAt.IsZero() {
		return 0
	}
	minutes := time.Since(m.startedAt).Minutes()
	if minutes < 0.05 {
		return 0
	}
	return float64(m.chaptersDone+m.chapters) / minutes
}

// byteRate is the download rate in bytes per second, averaged over the run like the chapter rate.
func (m *Model) byteRate() float64 {
	if m.startedAt.IsZero() {
		return 0
	}
	seconds := time.Since(m.startedAt).Seconds()
	if seconds < 1 || m.bytes == 0 {
		return 0
	}
	return float64(m.bytes) / seconds
}

func (m *Model) eta() (time.Duration, bool) {
	rate := m.speed()
	left := m.totalChaps - (m.chaptersDone + m.chapters)
	if rate <= 0 || left <= 0 {
		return 0, false
	}
	return time.Duration(float64(left) / rate * float64(time.Minute)), true
}

func humanDuration(d time.Duration) string {
	if d < time.Second {
		return "0с"
	}
	d = d.Round(time.Second)
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60
	seconds := int(d.Seconds()) % 60
	switch {
	case hours > 0:
		return fmt.Sprintf("%dч %02dм", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dм %02dс", minutes, seconds)
	default:
		return fmt.Sprintf("%dс", seconds)
	}
}

// pad keeps columns straight: %-38s in fmt counts bytes, and Cyrillic takes two bytes a letter.
func pad(value string, width int) string {
	if size := lipgloss.Width(value); size < width {
		return value + strings.Repeat(" ", width-size)
	}
	return value
}

func totalVolumes(a *app.App) int {
	total := 0
	for _, title := range a.State.Titles {
		total += len(title.Volumes)
	}
	return total
}

func countChapters(volumes []build.Volume) int {
	total := 0
	for _, volume := range volumes {
		total += len(volume.Chapters)
	}
	return total
}

func progressBar(done, total, width int) string {
	if total <= 0 {
		return styleMuted.Render(strings.Repeat("░", width))
	}
	filled := done * width / total
	if filled > width {
		filled = width
	}
	return styleBarOn.Render(strings.Repeat("█", filled)) + styleBarOff.Render(strings.Repeat("░", width-filled))
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
