# Demo of zero-setup auth: a private repository, first with no login, then with
# the GitHub CLI login you already have. Regenerate with `make demo` (needs vhs,
# ttyd, ffmpeg and a `gh auth login` or GITHUB_TOKEN that can read the repository
# below). No token is ever typed or printed: tweeze finds it by itself.
#
# It uses a throwaway private repository that holds nothing but an example
# config file. To record it with your own, change REPO and FILE.

Output demo/auth.mp4

Require tweeze

Set Shell "bash"
# The maintainer's font; without it the terminal falls back to another
# monospace font and the GIF looks a little different.
Set FontFamily "Berkeley Mono"
Set FontSize 18
Set Width 1400
Set Height 470
Set Padding 20
Set Theme "Catppuccin Mocha"
Set TypingSpeed 30ms
Set Framerate 25

# Off camera: an empty folder, a short prompt, and the repository to fetch.
Hide
Type "export PS1='$ ' TWEEZE_CONFIG_DIR=$(mktemp -d) REPO=bishalr0y/private-demo FILE=config.example.env BARE=$(dirname $(which tweeze)):/usr/bin:/bin && cd $(mktemp -d) && clear"
Enter
Show

Sleep 500ms
Type "# a private repository, with no login (a bare environment):"
Enter
Sleep 500ms
Type 'env -i PATH="$BARE" tweeze get $REPO/$FILE'
Enter
Hide
Wait+Screen@60s /gh auth login/
Show
Sleep 3s

Hide
Type "clear"
Enter
Show
Sleep 300ms

Type "# tweeze reuses the GitHub CLI login you already have:"
Enter
Sleep 400ms
Type "tweeze auth status"
Enter
Hide
Wait+Screen@60s /Rate limit/
Show
Sleep 3s
Type "tweeze get $REPO/$FILE"
Enter
Hide
Wait+Screen@60s /downloaded in/
Show
Sleep 3s
