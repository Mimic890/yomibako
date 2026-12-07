// Command yomibako downloads titles from book sites into EPUB and CBZ files.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/Mimic890/yomibako/internal/app"
	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/check"
	"github.com/Mimic890/yomibako/internal/config"
	"github.com/Mimic890/yomibako/internal/logx"
	"github.com/Mimic890/yomibako/internal/pipeline"
	"github.com/Mimic890/yomibako/internal/state"
	"github.com/Mimic890/yomibako/internal/tui"
	"github.com/Mimic890/yomibako/internal/version"
)

const usage = `yomibako - скачивание тайтлов в EPUB и CBZ

  yomibako add <ссылка> [--volumes 1-5 | --all] [--layout volumes|chapters|single]
                        [--format epub|cbz] [--force] [--no-images]
  yomibako volumes <ссылка>        тома тайтла и что уже скачано
  yomibako list [--json]           что отслеживается и сколько скачано
  yomibako new [--json] [--source ИМЯ]
                                   проверить, вышли ли новые главы
  yomibako cookie [list]           куки по источникам
  yomibako cookie set <источник> [--text "a=b; c=d" | --file PATH]
  yomibako cookie rm <источник>
  yomibako forget <ссылка>         убрать тайтл из state.json, файлы не трогать
  yomibako init                    создать папку проекта
  yomibako config                  путь к конфигу и его содержимое
  yomibako version

Без команды открывается интерактивное меню.

Флаг:
  -C, --dir DIR   папка проекта (по умолчанию текущая; ищется вверх, как у git)

Папка проекта: config.yml, state.json, cookies/, books/.
"yomibako init" создаёт их в текущей папке, без -C.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return runMenu(nil)
	}
	if strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help" && args[0] != "-v" && args[0] != "--version" {
		// `yomibako -C dir` opens the menu for that project directory.
		return runMenu(args)
	}

	command := args[0]
	rest := args[1:]

	switch command {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "-v", "--version":
		fmt.Println(version.Version)
		return nil
	case "init":
		return runInit(rest)
	case "add", "get", "download":
		return runAdd(rest)
	case "volumes", "vol":
		return runVolumes(rest)
	case "list", "ls":
		return runList(rest)
	case "new", "check":
		return runNew(rest)
	case "cookie", "cookies":
		return runCookie(rest)
	case "forget", "rm":
		return runForget(rest)
	case "config", "cfg":
		return runConfig(rest)
	case "menu", "tui":
		return runMenu(rest)
	default:
		return fmt.Errorf("неизвестная команда %q (см. yomibako help)", command)
	}
}

// ── shared plumbing ──────────────────────────────────────────────────────────────────────────────

// options are the flags every command understands.
type options struct {
	dir string
}

func (o *options) register(fs *flag.FlagSet) {
	fs.StringVar(&o.dir, "dir", "", "папка проекта")
	fs.StringVar(&o.dir, "C", "", "папка проекта")
}

// open loads the project directory and puts logging in line with the config.
func (o *options) open() (*app.App, error) {
	a, err := app.Open(o.dir)
	if err != nil {
		return nil, err
	}
	level := a.Config.LogLevel
	if level == "" || level == "info" {
		// The command line prints its own progress; only warnings and errors are worth the noise.
		level = "warn"
	}
	_ = logx.SetLevel(level)
	return a, nil
}

// commandContext is cancelled on Ctrl+C, which stops a long download cleanly.
func commandContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// reorderArgs moves flags in front of positional arguments. The standard flag package stops at
// the first non-flag token, so `add "<ссылка>" --all` would otherwise treat "--all" as a value.
func reorderArgs(args []string) []string {
	boolean := map[string]bool{"--no-images": true, "--all": true, "--force": true, "--json": true, "-h": true, "--help": true}
	flags := make([]string, 0, len(args))
	positional := make([]string, 0, len(args))

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") && !boolean[arg] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, arg)
	}
	return append(flags, positional...)
}

// ── init ────────────────────────────────────────────────────────────────────────────────────────

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	var o options
	o.register(fs)
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	dir, err := app.Init(o.dir)
	if err != nil {
		return err
	}
	fmt.Printf("папка проекта: %s\n", dir)
	fmt.Println("дальше: yomibako cookie set ranobelib и yomibako add <ссылка>")
	return nil
}

// ── add ─────────────────────────────────────────────────────────────────────────────────────────

func runAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	var o options
	o.register(fs)
	volumes := fs.String("volumes", "", "тома: 1-5 или 1,2,7")
	fs.StringVar(volumes, "v", "", "тома: 1-5 или 1,2,7")
	all := fs.Bool("all", false, "все тома")
	layout := fs.String("layout", "", "volumes, chapters или single")
	fileFormat := fs.String("format", "", "epub или cbz")
	force := fs.Bool("force", false, "пересобрать уже скачанное")
	noImages := fs.Bool("no-images", false, "не встраивать иллюстрации")
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	link := fs.Arg(0)
	if link == "" {
		return errors.New("нужна полная ссылка на тайтл")
	}

	a, err := o.open()
	if err != nil {
		return err
	}
	ctx, cancel := commandContext()
	defer cancel()

	fmt.Fprintln(os.Stderr, "читаю тайтл...")
	started := time.Now()
	results, err := a.Download(ctx, app.DownloadOptions{
		Link:     link,
		Volumes:  splitLabels(*volumes),
		All:      *all || strings.TrimSpace(*volumes) == "",
		Layout:   *layout,
		Format:   *fileFormat,
		Force:    *force,
		NoImages: *noImages,
		Progress: func(format string, formatArgs ...any) {
			line := fmt.Sprintf(format, formatArgs...)
			fmt.Fprintf(os.Stderr, "\r\033[K  %s", cut(line, 88))
		},
		OnVolume: func(done, total int, result pipeline.Result) {
			fmt.Fprintf(os.Stderr, "\r\033[K  [%d/%d] %s - %d глав, %s\n",
				done, total, build.VolumeTitle(result.Label), result.Chapters, pipeline.HumanSize(result.Size))
		},
	})
	fmt.Fprint(os.Stderr, "\r\033[K")
	if err != nil {
		return err
	}
	if len(results) == 0 {
		return nil
	}

	warnings := 0
	for _, result := range results {
		warnings += len(result.Warnings)
	}
	fmt.Printf("готово: %d файлов за %s\n", len(results), time.Since(started).Round(time.Second))
	for _, result := range results {
		fmt.Printf("  %s\n", result.Path)
	}
	if warnings > 0 {
		fmt.Printf("главы без текста: %d (файл собран из остальных)\n", warnings)
	}
	return nil
}

// splitLabels turns "1-5,7" into the pieces the app understands.
func splitLabels(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return strings.Split(value, ",")
}

// ── volumes ────────────────────────────────────────────────────────────────────────────────────

func runVolumes(args []string) error {
	fs := flag.NewFlagSet("volumes", flag.ContinueOnError)
	var o options
	o.register(fs)
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	link := fs.Arg(0)
	if link == "" {
		return errors.New("нужна полная ссылка на тайтл")
	}

	a, err := o.open()
	if err != nil {
		return err
	}
	ctx, cancel := commandContext()
	defer cancel()

	src, title, volumes, err := a.Plan(ctx, link)
	if err != nil {
		return err
	}

	recorded := a.State.Find(src.Name(), title.Slug)
	fmt.Printf("%s · %s\n\n", title.Title, a.Registry.Label(src.Name()))
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ТОМ\tГЛАВ\tСКАЧАНО")
	for _, volume := range volumes {
		have := "-"
		if recorded != nil {
			if known, ok := recorded.Volume(volume.Label); ok {
				have = fmt.Sprintf("да, %d глав", known.Chapters)
			}
		}
		fmt.Fprintf(w, "%s\t%d\t%s\n", build.VolumeTitle(volume.Label), len(volume.Chapters), have)
	}
	return w.Flush()
}

// ── list ──────────────────────────────────────────────────────────────────────────────────────

func runList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	var o options
	o.register(fs)
	asJSON := fs.Bool("json", false, "вывести JSON")
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}

	a, err := o.open()
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(a.State)
	}
	if len(a.State.Titles) == 0 {
		fmt.Println("пока ничего не скачано: yomibako add <ссылка>")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ТАЙТЛ\tИСТОЧНИК\tТОМОВ\tГЛАВ\tПОСЛЕДНИЙ")
	totalVolumes, totalChapters := 0, 0
	for _, title := range a.State.Titles {
		chapters := 0
		last := "-"
		for _, volume := range title.Volumes {
			chapters += volume.Chapters
			last = build.VolumeTitle(volume.Label)
		}
		totalVolumes += len(title.Volumes)
		totalChapters += chapters
		fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%s\n", title.Name, a.Registry.Label(title.Source), len(title.Volumes), chapters, last)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Printf("\nтайтлов: %d, томов: %d, глав: %d\n", len(a.State.Titles), totalVolumes, totalChapters)
	return nil
}

// ── new ───────────────────────────────────────────────────────────────────────────────────────

func runNew(args []string) error {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	var o options
	o.register(fs)
	asJSON := fs.Bool("json", false, "вывести JSON")
	only := fs.String("source", "", "только один источник")
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}

	a, err := o.open()
	if err != nil {
		return err
	}
	if len(a.State.Titles) == 0 {
		fmt.Println("пока ничего не отслеживается: yomibako add <ссылка>")
		return nil
	}

	ctx, cancel := commandContext()
	defer cancel()

	selected := make([]state.Title, 0, len(a.State.Titles))
	for _, title := range a.State.Titles {
		if *only != "" && title.Source != *only {
			continue
		}
		selected = append(selected, title)
	}

	reports := make([]check.Report, 0, len(selected))
	for i, title := range selected {
		if !*asJSON {
			fmt.Fprintf(os.Stderr, "\r  проверяю %d/%d: %s", i+1, len(selected), cut(title.Name, 60))
		}
		src, ok := a.Registry.ByName(title.Source)
		if !ok {
			reports = append(reports, check.Report{Title: title, Err: fmt.Errorf("источник %q не настроен", title.Source)})
			continue
		}
		report := check.Check(ctx, src, title)
		reports = append(reports, report)
		if report.Err == nil {
			if recorded := a.State.Find(title.Source, title.Slug); recorded != nil {
				recorded.CheckedAt = time.Now().UTC().Format(time.RFC3339)
			}
		}
	}
	if !*asJSON {
		fmt.Fprint(os.Stderr, "\r\033[K")
	}
	_ = a.Save()

	if *asJSON {
		return writeJSON(newsJSON(reports))
	}

	news := 0
	for _, report := range reports {
		if report.HasNews() {
			news++
			fmt.Printf("● %s\n  %s\n", report.Title.Name, report.Summary())
			continue
		}
		fmt.Printf("· %s - %s\n", report.Title.Name, report.Summary())
	}
	fmt.Printf("\nпроверено: %d, с новым: %d\n", len(reports), news)
	return nil
}

// ── cookie ────────────────────────────────────────────────────────────────────────────────────

func runCookie(args []string) error {
	action := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "list", "ls", "show":
			action = "list"
			args = args[1:]
		case "set", "add", "update":
			action = "set"
			args = args[1:]
		case "rm", "remove", "clear":
			action = "rm"
			args = args[1:]
		}
	}

	fs := flag.NewFlagSet("cookie", flag.ContinueOnError)
	var o options
	o.register(fs)
	text := fs.String("text", "", "строка Cookie: a=b; c=d")
	file := fs.String("file", "", "cookies.txt (Netscape) или файл с одной строкой")
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}

	a, err := o.open()
	if err != nil {
		return err
	}

	switch action {
	case "list":
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ИСТОЧНИК	ХОСТ	КУКИ")
		for _, info := range a.Cookies() {
			have := "-"
			if info.Cookies > 0 {
				have = fmt.Sprintf("%d", info.Cookies)
			}
			fmt.Fprintf(w, "%s	%s	%s\n", info.Label, info.Host, have)
		}
		if err := w.Flush(); err != nil {
			return err
		}
		fmt.Printf("\nпапка: %s\n", a.Config.CookiesPath())
		files := a.CookieFiles()
		if len(files) == 0 {
			fmt.Println("файлов нет: положи что угодно в папку или сделай yomibako cookie set <источник>")
			return nil
		}
		fmt.Printf("читается: %s\n", strings.Join(files, ", "))
		return nil

	case "rm":
		name := fs.Arg(0)
		if name == "" {
			return errors.New("укажи источник: yomibako cookie rm comx")
		}
		if err := a.ClearCookie(name); err != nil {
			return err
		}
		fmt.Printf("куки %s удалены\n", a.Registry.Label(name))
		return nil

	case "set":
		name := fs.Arg(0)
		if name == "" {
			return errors.New("укажи источник: yomibako cookie set ranobelib")
		}
		var body []byte
		switch {
		case *text != "":
			body = []byte(*text)
		case *file != "":
			body, err = os.ReadFile(*file)
			if err != nil {
				return err
			}
		default:
			fmt.Fprintf(os.Stderr, "вставь строку Cookie для %s и нажми Ctrl+D:\n", a.Registry.Label(name))
			body, err = io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
		}
		count, err := a.SetCookie(name, body)
		if err != nil {
			return err
		}
		fmt.Printf("куки %s обновлены: %d штук, файл %s\n", a.Registry.Label(name), count, a.Config.CookieFile(name))
		return nil
	}
	return nil
}

// ── forget / config ───────────────────────────────────────────────────────────────────────────

func runForget(args []string) error {
	fs := flag.NewFlagSet("forget", flag.ContinueOnError)
	var o options
	o.register(fs)
	yes := fs.Bool("yes", false, "не спрашивать")
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	link := fs.Arg(0)
	if link == "" {
		return errors.New("нужна ссылка или имя тайтла")
	}

	a, err := o.open()
	if err != nil {
		return err
	}

	var target *state.Title
	if src, slug, err := a.Registry.Resolve(link); err == nil {
		target = a.State.Find(src.Name(), slug)
	}
	if target == nil {
		for i := range a.State.Titles {
			if strings.EqualFold(a.State.Titles[i].Name, link) {
				target = &a.State.Titles[i]
				break
			}
		}
	}
	if target == nil {
		return fmt.Errorf("не нашёл %q в state.json", link)
	}
	if !*yes {
		fmt.Printf("убрать из state.json: %s (%s)? Файлы останутся. [y/N] ", target.Name, target.Slug)
		answer := ""
		_, _ = fmt.Scanln(&answer)
		if strings.ToLower(strings.TrimSpace(answer)) != "y" {
			fmt.Println("отменено")
			return nil
		}
	}
	name := target.Name
	a.Forget(target.Source, target.Slug)
	if err := a.Save(); err != nil {
		return err
	}
	fmt.Printf("убрано: %s\n", name)
	return nil
}

func runConfig(args []string) error {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	var o options
	o.register(fs)
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	a, err := o.open()
	if err != nil {
		return err
	}
	path := a.Config.ConfigPath()
	fmt.Printf("%s\n\n", path)
	body, err := os.ReadFile(path)
	if err != nil {
		fmt.Println("(файла нет, работают умолчания)")
	} else {
		fmt.Print(string(body))
		if !strings.HasSuffix(string(body), "\n") {
			fmt.Println()
		}
	}
	fmt.Printf("\nвыход: %s\nstate: %s\nкуки: %s\n", a.Config.OutPath(), a.Config.StatePath(), a.Config.CookiesPath())
	return nil
}

// ── menu ──────────────────────────────────────────────────────────────────────────────────────

func runMenu(args []string) error {
	fs := flag.NewFlagSet("menu", flag.ContinueOnError)
	var o options
	o.register(fs)
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	home, err := config.Home(o.dir)
	if err != nil {
		return err
	}
	return tui.Run(home)
}

// ── helpers ───────────────────────────────────────────────────────────────────────────────────

func writeJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

// cut shortens a line for a single-line progress view.
func cut(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-1]) + "…"
}

// newJSON is the machine-readable form of a report: the source object itself cannot be marshalled,
// and labels are what a script needs.
type newJSON struct {
	Title  string   `json:"title"`
	Source string   `json:"source"`
	Slug   string   `json:"slug"`
	New    []string `json:"new_volumes"`
	Grown  []grown  `json:"grown_volumes"`
	Error  string   `json:"error,omitempty"`
}

type grown struct {
	Label string `json:"label"`
	Have  int    `json:"have"`
	Site  int    `json:"site"`
}

func newsJSON(reports []check.Report) []newJSON {
	out := make([]newJSON, 0, len(reports))
	for _, report := range reports {
		item := newJSON{
			Title:  report.Title.Name,
			Source: report.Title.Source,
			Slug:   report.Title.Slug,
			New:    []string{},
			Grown:  []grown{},
		}
		if report.Err != nil {
			item.Error = report.Err.Error()
		}
		for _, volume := range report.New {
			item.New = append(item.New, volume.Label)
		}
		for _, update := range report.Updated {
			item.Grown = append(item.Grown, grown{Label: update.Label, Have: update.Have, Site: update.Site})
		}
		out = append(out, item)
	}
	return out
}
