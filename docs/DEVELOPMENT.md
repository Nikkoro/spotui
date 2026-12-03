# Developing spotui

## Building

Needs Go 1.25+ and cgo with `libogg`, `libvorbis`, `flac`, `mpg123` (and
`alsa` on Linux):

```sh
sudo apt install build-essential pkg-config libasound2-dev libvorbis-dev libogg-dev libflac-dev libmpg123-dev
go build ./cmd/spotui
```

A local build links the system's FLAC and mpg123. The release binaries for
Linux and Windows carry static vcpkg builds of the decoders instead, so the
Linux one needs only ALSA; see `.github/workflows/build.yml`. Every push to
`main` leaves binaries as build artifacts.

### Building on Windows

Natively, with audio through WASAPI: Go from go.dev (or
`winget install GoLang.Go`) and MSYS2 (`winget install MSYS2.MSYS2`) for
gcc and the decoders. Update MSYS2 (run it twice: the first run updates
pacman itself and stops), then install the UCRT64 packages:

```sh
C:/msys64/usr/bin/bash.exe -lc "pacman -Syu --noconfirm"
C:/msys64/usr/bin/bash.exe -lc "pacman -S --needed --noconfirm mingw-w64-ucrt-x86_64-gcc mingw-w64-ucrt-x86_64-pkgconf mingw-w64-ucrt-x86_64-flac mingw-w64-ucrt-x86_64-mpg123 mingw-w64-ucrt-x86_64-libvorbis mingw-w64-ucrt-x86_64-libogg"
```

Put `C:\msys64\ucrt64\bin` first on `PATH` (in Git Bash:
`export PATH="/c/msys64/ucrt64/bin:$PATH"` in `~/.bashrc`), then build
linking the decoders statically, as the release does:

```sh
export CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -DFLAC__NO_DLL" CGO_LDFLAGS="-O2 -g -static -lshlwapi"
go build ./cmd/spotui
go test -race ./...
```

Why the flags: MSYS2's `libogg` DLL does not export `ogg_stream_iovecin`,
which the vorbis binding links, so `-static` takes it from `libogg.a`;
FLAC's headers expect the DLL unless `FLAC__NO_DLL` is set; static
mpg123 needs `shlwapi`. The result is one `.exe` that needs only
Windows' own DLLs. The repository's `.gitattributes` keeps files LF
whatever `core.autocrlf` says; gofmt flags CRLF.

A Windows Terminal profile that builds and runs the checked-out branch
(the shader straight from `shaders/`):

```json
{
    "name": "spotui (dev)",
    "commandline": "\"C:\\Program Files\\Git\\bin\\bash.exe\" -lc \"cd ~/Projects/spotui && CGO_ENABLED=1 CGO_CFLAGS='-O2 -g -DFLAC__NO_DLL' CGO_LDFLAGS='-O2 -g -static -lshlwapi' go run ./cmd/spotui --debug; read -rp 'Enter closes the tab'\"",
    "experimental.pixelShaderPath": "C:\\Users\\you\\Projects\\spotui\\shaders\\spotui.hlsl",
    "padding": "0",
    "scrollbarState": "hidden"
}
```

## Tests and previews

```sh
go test -race ./...
```

Render sample screens without a Spotify connection:

```sh
PREVIEW_DIR=/tmp/frames go test -tags preview -run Preview ./internal/ui
python3 scripts/ans2png.py /tmp/frames/1-now-playing.ans /tmp/np.png 120 36
```

## Remote control and `spotui now`

`internal/remote` holds the three pieces; `cmd/spotui/remote.go` wires
them up. The socket (`spotui.sock` next to `config.toml`) takes one line
of JSON per connection (`{"cmd":"next","args":[]}`) and answers with one
(`{"ok":true}`); the handler passes it to the interface as a
`ui.RemoteMsg`, so commands act like keys (flashes, the heart) and the
answer waits for the player's result. The state file (`now.json` in the
cache folder) is built by `Model.remoteState` after every `Update`; the
publisher drops unchanged states, so it only writes on events. The
position is stored with its timestamp and readers move it on, which keeps
the file from changing every frame.

Try it against a running spotui:

```sh
go run ./cmd/spotui next
go run ./cmd/spotui now --json
watch -n1 go run ./cmd/spotui now --format "'{icon} {title} {bar} {pos}'"
```

## Playlist edits

Creating, renaming, deleting and moving go through the embedded player to
Spotify's playlist service (`third_party/go-librespot`, patch 10 in
`PATCHES.md`), not the Web API. The UI changes the list at once and sends
the change in the background; a failure reads the playlist again. To try
them, make a throwaway playlist with `N` and work on that: `x`/`U`, `J`/`K`,
`e`, `E`, and `X` at the end. `spotui --debug` logs each request's error.

## The Windows Terminal shader

`shaders/spotui.hlsl` is compiled by Windows Terminal, not by the build, so
a mistake only shows as WT's error dialog. While working on it, point a WT
profile straight at the repo's file (from WSL,
`\\wsl.localhost\<distro>\...\shaders\spotui.hlsl`, with `"padding": "0"`)
and open a new tab after each edit to reload it. WT compiles it when a tab
opens, so a heavy shader shows as a slow first start: keep `effect()`
called once and outside any loop, use no screen derivatives, and prefer
`[loop]` to `[unroll]` (see CLAUDE.md). `tools/shadertime` compiles it
with Windows' own `d3dcompiler_47.dll`, as WT does, and says whether it
compiles, how long it took and what the compiler warns about; `-each`
adds what each effect costs. About 1 s is where it should stay. On
Windows, `go run ./tools/shadertime`; from WSL:

```sh
GOOS=windows go build -o /tmp/shadertime.exe ./tools/shadertime
/tmp/shadertime.exe -each shaders/spotui.hlsl
```

(run it without a pipe: piped through WSL, a long run's output can get
lost). spotui sends the shader the
music through a row of data cells (layout at the top of both
`internal/ui/wtshader.go` and the `.hlsl`); a test checks that the two agree
on the signature, the cell and band counts and the style numbers.

## Tuning the effects to the music

Tune against real tracks, from numbers rather than by eye:

- `spotui --debug` logs a "shader values" line every second (with the
  playback position: energy, bass, the tempo and how sure of it the tracker
  is, the three MilkDrop-style bands) and a "shader frames" line every 5 s
  on how evenly frames go out; `grep` them in `spotui.log`.
- `wt_shader_style = "debug"` draws bars timed by the shader and by spotui
  side by side, with the spectrum and the beat values under them.
- chains (style 5) is the one heavy effect: each pixel marches only
  against the chains its ray passes near (`nearAxis`, a cylinder around
  each chain's axis), from where it comes within reach. The knobs are at
  the top of `chainAt` (life 20…40 s, depth 2.5…10, size, tilt, slide
  speed), the studio lights in `chainShade`, the dimming behind the lyrics
  at the top of `chains`, and slots and steps per `wt_shader_quality`
  (5/24, 7/32, 9/48: chains, steps per chain). Check a change on the
  slowest machine with `wt_shader_quality = "low"` and the "shader frames"
  log line.
- rain (style 6) is built from cells, each holding at most one light or
  drop that stays inside it, so no pixel looks at its neighbours: lights
  in `rainBokeh` (three layers, how many lit, sizes), drops in `rainDrops`
  (cell size, how fast a column slides, the stop-and-go), condensation in
  `rainDew`. Keep a drop's movement inside its cell, or it is cut off at
  the cell's edge.
- Easter eggs live in `internal/ui/eastereggs.go`: a part of a track's
  name, the style it shows, optionally a colour of its own (and `mono`,
  the whole effect in that colour: 128 added to the style in cell 4), and
  a greeting. A colour costs nothing to compile; a new scene does, so
  check it with `tools/shadertime`. Their styles are hidden from
  Settings and auto (`shaderHidden`); to see one without its track, set
  `wt_shader_style` to its style name in config.toml. Keep what they are
  out of commit messages, PRs and release notes: they are meant to be
  found.
- `SPOTUI_TEMPO_DUMP=track.csv spotui` records a track's levels (log
  energies only, no audio), and
  `SPOTUI_TEMPO_RECORDING=track.csv SPOTUI_TEMPO_EXPECT=148 go test -run OnRecording -v ./internal/viz`
  replays them through the tempo tracker as often as needed.

## Looking into Spotify's lyrics responses

Spotify's apps offer translations of the lyrics per track; spotui reads
only the lines so far. To see what a `color-lyrics` response holds:

```sh
SPOTUI_LYRICS_DUMP=/tmp/lyrics SPOTUI_LYRICS_LANG=pl spotui --debug
grep "color-lyrics" spotui.log
```

- With `--debug`, every response Spotify sends gets a log line on its
  shape: the keys, the language, and each of `alternatives` with its
  language and number of lines (never the text).
- `SPOTUI_LYRICS_DUMP` writes each response whole to `<folder>/<track id>.json`.
- `SPOTUI_LYRICS_LANG` sends `Accept-Language`; `SPOTUI_LYRICS_QUERY`
  adds query parameters (`a=1&b=2`) to try what the apps might send.
- Lyrics are cached on disk, so Spotify is only asked for tracks not seen
  before: play a new track, or `spotui clear-cache` first.

## Note transcription (experimental, `feature/piano`)

`internal/transcribe` runs Spotify's Basic Pitch model (Apache-2.0,
`third_party/basic-pitch/`) in pure Go: two seconds of 22,050 Hz mono in,
note / onset / pitch-contour activations for the 88 piano keys out (172
frames), then Basic Pitch's own note creation. `Transcribe` runs a whole
decoded track in the background, 142 frames kept per window (15 of context
each side), notes found over the last 10 s each time and settled behind.

- The weights (`basicpitch.bin`) and the goldens (`testdata/`) come from
  `tools/basicpitch/export.py` (steps in its header): onnxruntime on four
  synthetic signals, and Basic Pitch's note creation on its output.
  `tools/basicpitch/reference.py` is the network in NumPy, op by op; the Go
  code follows it. Regenerate both if the model changes.
- `go test ./internal/transcribe` checks the network against onnxruntime
  (within 5e-3), the notes against Basic Pitch's exactly, the plain-Go
  kernels too, and a 25 s piece end to end.
- Speed: `go test -run X -bench . ./internal/transcribe`. The convolutions
  are AVX2/FMA assembly on amd64 (`kernel_amd64.s`, two output blocks of 32
  at a time, eight accumulators), plain Go elsewhere. On the 2-core Xeon it
  was written on: about 33 ms a window on one goroutine, 26 on two, against
  onnxruntime's 35 / 33; a track transcribes at about 40x real time.

The piano view: `player.AnalysisHook` (vendored patch 14) hands every
loaded stream to `transcribe.Manager` (set up in `cmd/spotui/main.go`),
which transcribes it when `[piano] enabled` and caches the notes as
`notes/bp2-<track id>.json.gz` (bump `cacheVersion` when the model or note
creation changes). Note creation follows Basic Pitch's exactly, but with
notes from 5 frames (58 ms; `DefaultNoteParams`): its own 11 frames
(`BasicPitchNoteParams`, which the goldens use) dropped fast runs. Notes
of 1-2 frames are mostly blips, with a median velocity near 20 % against
about 45 % for real ones; `min_velocity` hides them. `internal/viz/piano.go` draws a frame from the notes
and the playhead; `internal/ui/piano.go` picks the keys and colours. The
preview renders it as `1b-piano` with invented notes.

The bars are drawn in eighths of a cell: each cell is split into two
colours at most (`splitCell` picks the split that keeps the most eighths
right: an empty eighth drawn in a colour counts four, a coloured one left
out two, a wrong colour one, so edges stay put and the gap before a
repeated note shows even inside a cell), and a part that is empty is
never given a background, so the WT shader shows through. Notes are
sorted by key and start each frame, so each knows the next on its key:
`pianoGap` eighths are left before it, and the key goes dark for
`pianoBlink` at least before it sounds. The keyboard is laid out by
`PianoRenderer.keyboard` as cells (`kbCell`: a character, its colour and
background), in half columns: every note lane is two columns, and each
white key takes its lane and its share of the black lanes beside it
(`blackShare`), so every edge falls between two cells and a lit key
never spills past its line; `TestPianoKeyboard` checks where the keys
sit, how wide they are and what lights up; `keyboardRows` sets its
height. Notes on black keys are drawn at `pianoBlackShade` brightness.
The view's playhead is `pianoClock` (`internal/ui/piano.go`), stepped on
every frame: the player's position snaps a few tens of ms at each event,
which showed as jerks. The view is drawn at 60 fps while on
screen (`pianoVisible`), the analysis staying at 30 as for the shader.
Measure the renderer with

```sh
go test -run X -bench Piano ./internal/viz
```

`BenchmarkPianoRenderer` is what the view does (buffers kept);
`BenchmarkRenderPiano` starts each frame from nothing. On a Ryzen 7800X3D:
about 32 µs a frame, 1 allocation (85 µs and 144 before #92).

## Vendored dependencies

`third_party/go-librespot` (the embedded Spotify Connect player) and
`third_party/pulse` (its PulseAudio client) carry small patches: the PCM tap
for the visualizer, DJ requests, the client identity Spotify expects, a
PulseAudio start that cannot hang, and more. Each is described in
[`third_party/PATCHES.md`](../third_party/PATCHES.md).

## Releases

Publishing a release on GitHub (which creates its `v*` tag), or pushing a
`v*` tag, runs `.github/workflows/release.yml`: it builds the Linux and
Windows binaries, attaches them with a `SHA256SUMS` file, and `spotui update`
picks them up.

CI installs its system packages with `.github/scripts/apt-install.sh`, not
apt-get directly: apt on the hosted runners sometimes stalls or crawls (a
mirror that stops answering or sends 50 KB/s, man-db's trigger). The .deb
files are cached (`~/apt-cache`), so once a run has them the next installs
without downloading; each try has a hard time limit, a stalled one is
killed and retried, and the step gives up after 15 minutes.

What runs when (`build.yml`): pushes to main and every PR, but not for
changes to Markdown or `docs/` only. A new push to a PR cancels the run
still going for the old one. Linux and Windows build side by side.

## Being polite to APIs

Every outside API spotui talks to is rate limited on its side, so each
client caches and backs off:

- Spotify Web API: answers cached (search 10 min, recently played 2 min,
  top lists 1 h), one global back-off on 429 honouring `Retry-After`.
- Spotify lyrics (asked first): answers cached on disk, misses for a day;
  a 429 stops asking until its `Retry-After`; a network error falls
  through to LRCLIB without being remembered.
- LRCLIB: one request at a time, debounced lookups, `Retry-After` with
  jitter, misses cached on disk.
- GitHub releases: one conditional request (ETag) per `spotui update`, at
  most one a day from the UI, rate-limit resets remembered.

The history of what was built is in [FEATURES.md](FEATURES.md).
