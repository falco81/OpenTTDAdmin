# Browser client

The live game is the OpenTTD 16.0 source compiled to WebAssembly with `openttd.patch`, which
adds a function to scroll to a tile and lets the browser draw letters that the font of the game does not have
(Cyrillic, Greek, Chinese and others), and two replaced files from `os/emscripten/`:

* `pre.js`: starts the client as a spectator of this server and routes every
  connection through the authenticated WebSocket `/ws/game`
* `shell.html`: the page around the game

OpenTTD is licensed under the GPL, version 2. Its source is at
<https://github.com/OpenTTD/OpenTTD/tree/16.0>. The base graphics are OpenGFX, also GPL v2.

## Building

The server can do this by itself, see *Live game and map for another version* in the main README and `src/clientbuild.go`.
By hand:

The client version must be exactly the version of the game server.

1. Get the OpenTTD source of that version and copy `pre.js` and `shell.html` over
   the files in `os/emscripten/`. Apply the patch: `patch -p1 < openttd.patch`. For another version also change the version in
   `shell.html` (`version_string`).
2. Follow `os/emscripten/README.md` of OpenTTD. Emscripten 4.0.9 with binaryen 123
   was used for the shipped files.
3. Before linking, copy the OpenGFX files (`ogfx*.grf`, `opengfx.obg`) into `baseset/`
   of the build directory.
4. Regenerate the settings list, see `tools/gen_settings.py`.
5. Run `./build.sh --client <build directory>` in the project directory.
