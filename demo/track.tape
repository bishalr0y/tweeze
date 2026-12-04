# Demo of tracking: add a folder, edit a file, see what changed, update.
# Regenerate with `make demo` (needs vhs, ttyd, ffmpeg and a GitHub token).
#
# Upstream has to change on cue, and a tag never does. So it adds the folder at
# v15.0.0, then, to stand in for "weeks later", points the tracked ref at
# v15.2.0 (the lockfile's ref line) and lets tweeze notice the difference. Between
# those two tags .gitignore and package.json change and next.config.ts appears,
# which is the same for everyone, every time.

Output demo/track.mp4

Require tweeze

Set Shell "bash"
# The maintainer's font; without it the terminal falls back to another
# monospace font and the GIF looks a little different.
Set FontFamily "Berkeley Mono"
Set FontSize 20
Set Width 1200
Set Height 520
Set Padding 20
Set Theme "Catppuccin Macchiato"
Set TypingSpeed 30ms
Set Framerate 25

# Waiting for the network is hidden, so the recording shows results, not spinners.

# Off camera: an empty git project and a short prompt.
Hide
Type "export PS1='$ ' TWEEZE_CONFIG_DIR=$(mktemp -d) && cd $(mktemp -d) && git init -q && clear"
Enter
Show

Sleep 400ms
Type "tweeze add vercel/next.js/examples/hello-world@v15.0.0 -o hello"
Sleep 300ms
Enter
Hide
Wait+Screen@60s /tracked hello/
Show
Sleep 1.5s

Type "tweeze status"
Enter
Hide
Wait+Screen@60s /up to date/
Show
Sleep 1.5s

Hide
Type "clear"
Enter
Show
Sleep 300ms

# An edit of ours, which update must never throw away.
Type "echo '// my note' >> hello/README.md"
Enter
Sleep 600ms
Type "tweeze status"
Enter
Hide
Wait+Screen@60s /locally modified/
Show
Sleep 2s

Hide
Type "clear"
Enter
Show
Sleep 300ms

# Time passes: upstream moves on.
Type "# weeks later, upstream has moved on to v15.2.0"
Enter
Sleep 500ms
Type "sed -i.bak 's/v15.0.0/v15.2.0/' tweeze.lock && rm tweeze.lock.bak"
Enter
Sleep 600ms
Type "tweeze status"
Enter
Hide
Wait+Screen@60s /added upstream/
Show
Sleep 3s

Hide
Type "clear"
Enter
Show
Sleep 300ms

Type "tweeze diff hello | head -14"
Enter
Hide
Wait+Screen@60s /upstream/
Show
Sleep 3.5s

Hide
Type "clear"
Enter
Show
Sleep 300ms

Type "tweeze update"
Enter
Hide
Wait+Screen@60s /kept/
Show
Sleep 3s
Type "tweeze status"
Enter
Hide
Wait+Screen@60s /locally modified/
Show
Sleep 3s
