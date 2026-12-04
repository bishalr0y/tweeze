# Demo of the terminal browser. Regenerate with `make demo` (needs vhs, ttyd,
# ffmpeg and a GitHub token: GITHUB_TOKEN or a `gh auth login`).
#
# It browses a pinned tag, so the repository's content, and so the GIF, does not
# change when next.js does. Each step waits for what it needs on the screen
# rather than for a fixed time, so a slow network does not break the recording.

# vhs records video; the Makefile turns it into the GIF (a better palette than
# vhs's own GIF encoder gives: crisp text, a smaller file).
Output demo/browse.mp4

Require tweeze

Set Shell "bash"
# The maintainer's font; on a machine without it the terminal falls back to
# another monospace font and the GIF looks a little different.
Set FontFamily "Berkeley Mono"
Set FontSize 18
Set Width 1440
Set Height 860
Set Padding 16
Set Theme "Catppuccin Macchiato"
Set TypingSpeed 45ms
Set Framerate 25

# Setup, off camera: an empty working directory and no remembered repositories.
Hide
Type "export PS1='$ ' TWEEZE_CONFIG_DIR=$(mktemp -d) && cd $(mktemp -d) && clear"
Enter
Show

Sleep 400ms
Type "tweeze browse vercel/next.js@v15.0.0"
Sleep 300ms
Enter
# Loading a 50,000-file tree takes a few seconds: show a moment of it, not all.
Sleep 1s
Hide
Wait+Screen@60s /nothing selected/
Show
Sleep 700ms

# Jump to a folder in a 269-entry examples/ with the whole-repo filter, and open it.
Type "/"
Type "blog-starter"
Wait+Screen@20s /matches/
Sleep 700ms
Enter
Sleep 300ms
Enter

# The README, rendered, with the list on the left.
Down 4
Wait+Screen@20s /statically generated/
Sleep 1.2s
Ctrl+D
Sleep 600ms
Space
Sleep 400ms

# Pick two more files from anywhere in the folder with the filter.
Type "/"
Type "blog-starter/tailwind"
Wait+Screen@20s /tailwind.config.ts/
Sleep 700ms
Space
Ctrl+U
Type "blog-starter/src/app/page"
Sleep 900ms
Space
Sleep 500ms
Escape
Sleep 500ms

# Download the three.
Type "d"
Wait+Screen@20s /destination:/
Sleep 1.2s
Enter
Wait+Screen@60s /downloaded in/
Sleep 1.2s
Enter
Sleep 400ms
Type "q"
Sleep 300ms

# What landed on disk.
Type "find blog-starter -type f | sort"
Enter
Sleep 1.5s
