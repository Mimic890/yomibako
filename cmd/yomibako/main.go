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
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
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
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/state"
	"github.com/Mimic890/yomibako/internal/tui"
	"github.com/Mimic890/yomibako/internal/version"
)

const usage = `yomibako - скачивание тайтлов в EPUB и CBZ

  yomibako add <ссылка>            карточка в state.json, без скачивания
  yomibako get <ссылка|имя> [--volumes 1-5 | --all] [--layout L] [--format F]
                            [--new] [--append | --rebuild] [--force] [--no-images] [--yes]
                                   скачать тома (спросит раскладку и формат);
                                   --new - только главы, которых нет в файлах
  yomibako volumes <ссылка|имя>    тома тайтла и что уже скачано
  yomibako list [--json]           что отслеживается и сколько скачано
  yomibako new [--json] [--source ИМЯ]
                                   проверить, вышли ли новые главы
  yomibako status <ссылка|имя> [completed|ongoing|auto]
                                   закончен тайтл или ещё выходит
  yomibako sync [--fix] [--json]   сверить сайт, state.json и файлы на диске
  yomibako upgrade [--check] [--ref main]
                                   пересобрать и поставить свежий бинарник
  yomibako cookie [list]           куки по источникам
  yomibako cookie set <источник> [--text "a=b; c=d" | --file PATH]
  yomibako cookie rm <источник>
  yomibako forget <ссылка|имя>     убрать тайтл из state.json, файлы не трогать
  yomibako init                    создать папку проекта
  yomibako config                  путь к конфигу и его содержимое
  yomibako version

Раскладки: volumes, volume-folder, chapters, volume-chapters, single.

Без команды открывается интерактивное меню.

Флаг:
  -C, --dir DIR   папка проекта (по умолчанию текущая; ищется вверх, как у git)

Папка проекта: config.yml, state.json, cookies/, books/.
"yomibako init" создаёт их в текущей папке, без -C.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", err)
		if errors.Is(err, source.ErrCredentials) {
			// The utility reads the cookies folder on every request, so a fresh line takes effect on
			// the next run - say so instead of leaving the user to restart anything.
			fmt.Fprintln(os.Stderr, "куки: yomibako cookie set <источник> --text \"a=b; c=d\" (старые с теми же именами заменятся)")
		}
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
	case "add":
		return runAdd(rest)
	case "get", "download", "pull":
		return runGet(rest)
	case "volumes", "vol":
		return runVolumes(rest)
	case "list", "ls":
		return runList(rest)
	case "new", "check":
		return runNew(rest)
	case "status", "state":
		return runStatus(rest)
	case "sync":
		return runSync(rest)
	case "upgrade", "update", "self-update":
		return runUpgrade(rest)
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
	boolean := map[string]bool{
		"--no-images": true, "--all": true, "--force": true, "--json": true, "-h": true, "--help": true,
		"--new": true, "--append": true, "--rebuild": true, "--check": true, "--fix": true, "--yes": true,
	}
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

// runAdd reads the title card and writes it to state.json. Nothing is downloaded here: the download
// command asks how to store the title before it starts.
func runAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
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

	info, err := a.Add(ctx, link)
	if err != nil {
		return err
	}
	printInfo(a, info)
	return nil
}

// printInfo is the card add prints: what the site says, and what the state already has.
func printInfo(a *app.App, info app.Info) {
	fmt.Println(info.Title.Title)
	if len(info.Title.AlternativeTitles) > 0 {
		fmt.Println("  также:", strings.Join(info.Title.AlternativeTitles, ", "))
	}
	if len(info.Title.Authors) > 0 {
		fmt.Println("  автор:", strings.Join(info.Title.Authors, ", "))
	}
	line := a.Registry.Label(info.SourceName) + " · " + string(info.Kind)
	if info.Title.Status != "" {
		line += " · " + info.Title.Status
	}
	fmt.Println("  " + line)

	chapters := 0
	for _, volume := range info.Volumes {
		chapters += len(volume.Chapters)
	}
	fmt.Printf("  томов: %d, глав: %d\n", len(info.Volumes), chapters)
	for i, volume := range info.Volumes {
		if i == 5 {
			fmt.Printf("  … и ещё %d томов\n", len(info.Volumes)-i)
			break
		}
		fmt.Printf("    %-10s %d глав\n", build.VolumeTitle(volume.Label), len(volume.Chapters))
	}
	if info.Known > 0 {
		fmt.Printf("  в state.json уже записано файлов: %d\n", info.Known)
	}
	fmt.Printf("\nзаписал в state.json: %s\n", a.Config.StatePath())
	fmt.Println("качать: yomibako get \"" + info.Title.Title + "\"")
}

// listTitles prints the tracked titles numbered, the way get accepts them.
func listTitles(a *app.App) error {
	if len(a.State.Titles) == 0 {
		return errors.New("в state.json пусто: yomibako add <ссылка>")
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "№\tТАЙТЛ\tИСТОЧНИК\tФАЙЛОВ")
	for i, title := range a.State.Titles {
		fmt.Fprintf(w, "%d\t%s\t%s\t%d\n", i+1, title.Name, a.Registry.Label(title.Source), len(title.Volumes))
	}
	return w.Flush()
}

// ── get ─────────────────────────────────────────────────────────────────────────────────────────

// runGet downloads a title that add recorded. The layout and the format are asked before anything
// is fetched, so one command never guesses how a book should be stored.
func runGet(args []string) error {
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	var o options
	o.register(fs)
	volumes := fs.String("volumes", "", "тома: 1-5 или 1,2,7")
	fs.StringVar(volumes, "v", "", "тома: 1-5 или 1,2,7")
	all := fs.Bool("all", false, "все тома")
	layout := fs.String("layout", "", "volumes, volume-folder, chapters, volume-chapters, single")
	fileFormat := fs.String("format", "", "epub или cbz")
	onlyNew := fs.Bool("new", false, "только главы, которых ещё нет в файлах")
	appendMode := fs.Bool("append", false, "дописать новые главы в существующий файл")
	rebuildMode := fs.Bool("rebuild", false, "пересобрать файл с новыми главами целиком")
	force := fs.Bool("force", false, "пересобрать уже скачанное")
	noImages := fs.Bool("no-images", false, "не встраивать иллюстрации")
	yes := fs.Bool("yes", false, "не спрашивать, взять раскладку и формат по умолчанию")
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	input := fs.Arg(0)

	a, err := o.open()
	if err != nil {
		return err
	}
	if input == "" {
		if err := listTitles(a); err != nil {
			return err
		}
		return errors.New("выбери тайтл: yomibako get <номер|имя|ссылка>")
	}
	if number, err := strconv.Atoi(input); err == nil && number >= 1 && number <= len(a.State.Titles) {
		input = a.State.Titles[number-1].Name
	}
	tracked, _, err := a.Tracked(input)
	if err != nil {
		return err
	}
	kind := source.Kind(tracked.Kind)

	chosenLayout := *layout
	chosenFormat := *fileFormat
	if interactive() && !*yes {
		if chosenLayout == "" {
			options := app.LayoutsFor(kind)
			titles := make([]string, 0, len(options))
			for _, option := range options {
				titles = append(titles, build.LayoutTitle(option))
			}
			chosenLayout, err = ask("как сохранять?", options, titles)
			if err != nil {
				return err
			}
		}
		if chosenFormat == "" {
			options := build.Formats(kind)
			titles := make([]string, 0, len(options))
			for _, option := range options {
				titles = append(titles, build.FormatTitle(option))
			}
			chosenFormat, err = ask("в каком формате?", options, titles)
			if err != nil {
				return err
			}
		}
	}
	if *yes {
		if chosenLayout == "" {
			chosenLayout = firstNonEmpty(tracked.Layout, app.DefaultLayout(kind))
		}
		if chosenFormat == "" {
			chosenFormat = firstNonEmpty(tracked.Format, app.DefaultFormat(kind))
		}
	}
	if chosenLayout == "" || chosenFormat == "" {
		return errors.New("нужно указать --layout и --format (в неинтерактивном режиме спрашивать некого)")
	}
	update := app.UpdateAppend
	switch {
	case *appendMode:
		update = app.UpdateAppend
	case *rebuildMode:
		update = app.UpdateRebuild
	case tracked.Update != "":
		update = tracked.Update
	}

	ctx, cancel := commandContext()
	defer cancel()

	if interactive() && !*yes && !*appendMode && !*rebuildMode {
		// The mode only matters when a file already exists and lacks chapters, so the volumes are
		// planned first; asking about append and rebuild on a fresh download would be noise.
		if _, _, volumes, err := a.PlanFor(ctx, input); err == nil {
			planTitle := *tracked
			planTitle.Layout = chosenLayout
			if a.NeedsUpdate(&planTitle, volumes, chosenLayout) {
				options := []string{app.UpdateAppend, app.UpdateRebuild}
				titles := []string{"дописать новые главы в существующий файл", "пересобрать файл с новыми главами целиком"}
				update, err = ask("файл уже есть, что делать с новыми главами?", options, titles)
				if err != nil {
					return err
				}
			}
		}
	}

	fmt.Fprintf(os.Stderr, "%s · %s · %s\n", tracked.Name, build.LayoutTitle(chosenLayout), build.FormatTitle(chosenFormat))
	started := time.Now()
	results, err := a.Download(ctx, app.DownloadOptions{
		Link:     input,
		Volumes:  splitLabels(*volumes),
		All:      *all || strings.TrimSpace(*volumes) == "",
		New:      *onlyNew,
		Layout:   chosenLayout,
		Format:   chosenFormat,
		Update:   update,
		Force:    *force,
		NoImages: *noImages,
		Progress: func(format string, formatArgs ...any) {
			line := fmt.Sprintf(format, formatArgs...)
			fmt.Fprintf(os.Stderr, "\r\033[K  %s", cut(line, 88))
		},
		OnVolume: func(done, total int, result pipeline.Result) {
			fmt.Fprintf(os.Stderr, "\r\033[K  [%d/%d] %s - %d глав, %s\n",
				done, total, fileLabel(result), result.Chapters, pipeline.HumanSize(result.Size))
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

// fileLabel names one finished file in the progress line.
func fileLabel(result pipeline.Result) string {
	if result.Parent != "" {
		return build.VolumeTitle(result.Parent) + ": " + result.Label
	}
	return build.VolumeTitle(result.Label)
}

// ask offers numbered choices and returns what the user picked.
func ask(question string, options, titles []string) (string, error) {
	if len(options) == 0 {
		return "", errors.New("нечего выбирать")
	}
	fmt.Println(question)
	for i, option := range options {
		fmt.Printf("  %d) %s\n", i+1, titleAt(titles, i, option))
	}
	for {
		fmt.Print("номер: ")
		var answer string
		if _, err := fmt.Scanln(&answer); err != nil {
			return "", errors.New("ответа нет: укажи --layout и --format")
		}
		if number, err := strconv.Atoi(answer); err == nil && number >= 1 && number <= len(options) {
			return options[number-1], nil
		}
		for _, option := range options {
			if strings.EqualFold(answer, option) {
				return option, nil
			}
		}
		fmt.Println("нет такого варианта, попробуй ещё")
	}
}

func titleAt(titles []string, index int, fallback string) string {
	if index < len(titles) {
		return titles[index]
	}
	return fallback
}

// interactive reports whether there is a terminal to ask questions in.
func interactive() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// firstNonEmpty returns the first value that is not blank.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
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

	src, title, volumes, err := a.PlanFor(ctx, link)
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
			if count, ok := recorded.Downloaded(volume.Label); ok {
				have = fmt.Sprintf("да, %d глав", count)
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
	skipped := 0
	for i, title := range selected {
		if reason := check.SkipReason(title); reason != "" {
			// A finished title is not asked about at all: the site would answer with the same
			// chapters forever.
			reports = append(reports, check.Report{Title: title, Skipped: reason})
			skipped++
			continue
		}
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
	fmt.Printf("\nпроверено: %d, с новым: %d", len(reports)-skipped, news)
	if skipped > 0 {
		fmt.Printf(", завершённых пропущено: %d (yomibako status <тайтл> ongoing вернёт в проверку)", skipped)
	}
	fmt.Println()
	return nil
}

// ── status ───────────────────────────────────────────────────────────────────────────────────

// runStatus shows or changes whether a title is finished. A finished title is not asked about when
// the utility looks for new chapters, so the site is not polled for a book that ended years ago.
func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	var o options
	o.register(fs)
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}

	a, err := o.open()
	if err != nil {
		return err
	}
	input := fs.Arg(0)
	if input == "" {
		if len(a.State.Titles) == 0 {
			fmt.Println("пока ничего не отслеживается: yomibako add <ссылка>")
			return nil
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ТАЙТЛ\tСТАТУС")
		for _, title := range a.State.Titles {
			fmt.Fprintf(w, "%s\t%s\n", title.Name, check.StatusText(title))
		}
		return w.Flush()
	}
	if number, err := strconv.Atoi(input); err == nil && number >= 1 && number <= len(a.State.Titles) {
		input = a.State.Titles[number-1].Name
	}
	tracked, _, err := a.Tracked(input)
	if err != nil {
		return err
	}

	value := strings.ToLower(strings.TrimSpace(fs.Arg(1)))
	if value == "" {
		fmt.Printf("%s: %s\n", tracked.Name, check.StatusText(*tracked))
		fmt.Println("задать: yomibako status <тайтл> completed | ongoing | auto")
		return nil
	}

	var ended *bool
	switch value {
	case "completed", "complete", "finished", "done", "завершён", "завершен", "закончен":
		yes := true
		ended = &yes
	case "ongoing", "active", "выходит", "продолжается":
		no := false
		ended = &no
	case "auto", "site", "сайт":
		ended = nil
	default:
		return fmt.Errorf("не понял %q: completed, ongoing или auto", value)
	}
	if !a.SetEnded(tracked.Source, tracked.Slug, ended) {
		return fmt.Errorf("не нашёл %q в state.json", input)
	}
	if err := a.Save(); err != nil {
		return err
	}
	fmt.Printf("%s: %s\n", tracked.Name, check.StatusText(*a.State.Find(tracked.Source, tracked.Slug)))
	return nil
}

// ── sync ──────────────────────────────────────────────────────────────────────────────────────

// runSync compares every tracked title with the site and with the disk. --fix drops records whose
// files are gone and adopts files that are clearly a volume of the title.
func runSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	var o options
	o.register(fs)
	fix := fs.Bool("fix", false, "починить: убрать записи без файлов, принять файлы, которых нет в базе")
	asJSON := fs.Bool("json", false, "вывести JSON")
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

	reports := a.Sync(ctx)
	if *asJSON {
		return writeJSON(reports)
	}

	broken, fixed := 0, 0
	for i, report := range reports {
		if !*asJSON {
			fmt.Fprintf(os.Stderr, "\r  сверяю %d/%d: %s", i+1, len(reports), cut(report.Title.Name, 60))
		}
		if !report.Clean() {
			broken++
		}
		if *fix && report.HasWork() {
			a.Apply(report)
			fixed++
		}
	}
	fmt.Fprint(os.Stderr, "\r\033[K")

	for _, report := range reports {
		printSync(a, report)
	}
	fmt.Printf("тайтлов: %d, расходятся: %d", len(reports), broken)
	if *fix {
		fmt.Printf(", починил: %d", fixed)
	}
	fmt.Println()
	if !*fix && broken > 0 {
		fmt.Println("починить: yomibako sync --fix")
	}
	return nil
}

// printSync renders one title: what the site has, what the state claims and what the disk holds.
func printSync(a *app.App, report app.SyncTitle) {
	title := report.Title
	fmt.Printf("\n%s · %s\n", title.Name, a.Registry.Label(title.Source))
	if report.Err != nil {
		fmt.Printf("  сайт: недоступен (%v)\n", report.Err)
	} else {
		fmt.Printf("  сайт:  %d томов, %d глав\n", len(report.Site), report.SiteChapters)
	}
	recordedChapters := 0
	for _, volume := range title.Volumes {
		if volume.Chapters > 0 {
			recordedChapters += volume.Chapters
		} else {
			recordedChapters++
		}
	}
	if title.Layout == "" {
		fmt.Printf("  база:  %d файлов (ещё не качался)\n", report.Recorded)
	} else {
		fmt.Printf("  база:  %d файлов, %d глав (%s)\n", report.Recorded, recordedChapters, title.Layout)
	}
	fmt.Printf("  диск:  %d из %d записанных файлов лежит локально\n", report.OnDisk, report.Recorded)

	if len(report.Missing) > 0 {
		fmt.Printf("  локально нет: %s (база всё равно считает их скачанными)\n", joinVolumes(report.Missing))
	}
	if len(report.Adoptable) > 0 {
		parts := make([]string, 0, len(report.Adoptable))
		for _, volume := range report.Adoptable {
			parts = append(parts, fmt.Sprintf("%s (%d глав)", build.VolumeTitle(volume.Label), volume.Chapters))
		}
		fmt.Printf("  на диске, но не в базе: %s\n", strings.Join(parts, ", "))
	}
	if len(report.Orphans) > 0 {
		fmt.Printf("  лишние файлы: %s\n", strings.Join(report.Orphans, ", "))
	}
	if len(report.New) > 0 {
		fmt.Printf("  на сайте новое: %d томов (%s)\n", len(report.New), volumeLabels(report.New))
	}
	for _, update := range report.Grown {
		fmt.Printf("  вырос: %s (%d → %d глав)\n", build.VolumeTitle(update.Label), update.Have, update.Site)
	}
	if report.Clean() {
		fmt.Println("  всё сходится")
	}
}

func joinVolumes(volumes []state.Volume) string {
	parts := make([]string, 0, len(volumes))
	for i, volume := range volumes {
		if i == 8 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, build.VolumeTitle(volume.Label))
	}
	return strings.Join(parts, ", ")
}

func volumeLabels(volumes []build.Volume) string {
	parts := make([]string, 0, len(volumes))
	for i, volume := range volumes {
		if i == 8 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, volume.Label)
	}
	return strings.Join(parts, ", ")
}

// ── upgrade ───────────────────────────────────────────────────────────────────────────────────

// runUpgrade rebuilds the utility from the repository and puts the fresh binary where the current
// one lies, so updating is one word instead of a go install line with a proxy override.
func runUpgrade(args []string) error {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	var o options
	o.register(fs)
	checkOnly := fs.Bool("check", false, "только показать, что стоит сейчас")
	ref := fs.String("ref", "main", "что ставить: main или тег")
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	current := version.Version
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		current += " (" + info.Main.Version + ")"
	}
	fmt.Printf("бинарник: %s\nсейчас:   %s\n", exe, current)
	if *checkOnly {
		return nil
	}

	goTool, err := exec.LookPath("go")
	if err != nil {
		return errors.New("нужен Go в PATH: go install github.com/Mimic890/yomibako/cmd/yomibako@" + *ref)
	}

	fmt.Printf("ставлю %s...\n", *ref)
	command := exec.Command(goTool, "install", "github.com/Mimic890/yomibako/cmd/yomibako@"+*ref)
	// The module proxy caches "latest" for a while, so the git source is asked directly: otherwise an
	// update right after a push silently installs the previous commit.
	command.Env = append(os.Environ(), "GOBIN="+filepath.Dir(exe), "GOPROXY=direct")
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("не поставилось (%w): проверь, что %s доступна на запись", err, filepath.Dir(exe))
	}
	fmt.Println("готово:", exe)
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
	Title   string   `json:"title"`
	Source  string   `json:"source"`
	Slug    string   `json:"slug"`
	New     []string `json:"new_volumes"`
	Grown   []grown  `json:"grown_volumes"`
	Skipped string   `json:"skipped,omitempty"`
	Error   string   `json:"error,omitempty"`
}

type grown struct {
	Label string `json:"label"`
	Have  int    `json:"have"`
	Site  int    `json:"site"`
	// Changed is how many chapters the site has rewritten inside the file that is already here.
	Changed int `json:"changed,omitempty"`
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
		item.Skipped = report.Skipped
		for _, volume := range report.New {
			item.New = append(item.New, volume.Label)
		}
		for _, update := range report.Updated {
			item.Grown = append(item.Grown, grown{
				Label:   update.Label,
				Have:    update.Have,
				Site:    update.Site,
				Changed: len(update.Changed),
			})
		}
		out = append(out, item)
	}
	return out
}
