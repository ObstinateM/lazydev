# Records demo.gif, the picture at the top of the README.
#
# Needs lazydev in the PATH, Docker, Python 3, and vhs. In this folder:
#
#   nix shell nixpkgs#vhs -c vhs demo.tape
#   nix shell nixpkgs#gifsicle -c gifsicle -O3 --lossy=15 -b demo.gif
#
# The stack runs with a home of its own, and is stopped at the end, with the
# volume of its database.

Output demo.gif

Set Shell bash
Set FontSize 15
Set Width 1280
Set Height 720
Set Padding 12
Set Framerate 20
Set TypingSpeed 70ms

Hide
Type "export LAZYDEV_HOME=$(cd $(mktemp -d /tmp/lazydev-demo.XXXX) && pwd -P);export LAZYDEV_CONFIG_DIR=$LAZYDEV_HOME/config PS1='$ '"
Enter
Type "lazydev up --wait --timeout 2m >/dev/null && clear"
Enter
Sleep 20s
Show

Type "lazydev"
Sleep 400ms
Enter
Sleep 3.5s

# billing runs here. Send it to the integration environment.
Type "2"
Sleep 300ms
Down 4
Sleep 1.2s
Type "m"
Sleep 1.5s
Down
Sleep 3s
Enter
Sleep 4s

# orders restarted with the new address, catalog kept its process.
Up
Sleep 3.5s
Type "0"
Sleep 300ms
Type "]"
Sleep 3s
Type "q"
Sleep 300ms

Hide
Type "lazydev down >/dev/null; lazydev daemon stop >/dev/null; docker volume ls -q --filter label=lazydev.home=$LAZYDEV_HOME | xargs docker volume rm >/dev/null 2>&1"
Enter
Sleep 8s
