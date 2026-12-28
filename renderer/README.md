# Map renderer

The web map is drawn by OpenTTD 16.0 itself. `tileserver.cpp` is compiled into it and
answers requests for pictures on a local socket. `openttd.patch` adds the start of the
tile server to the null video driver and allows a build without a window.

The program is started by the web service with a copy of the running game and ends when
nobody has looked at the map for 15 minutes. It is separate from the game server.

`modtool.cpp` uses the same program for mods and add-ons: it describes NewGRF files, computer players and game scripts,
tries a list of mods on a small map, changes the list of a saved game and draws scenarios from above. It does one job given in the environment variable `OPENTTD_MOD_JOB` and ends.

## Building

1. Get the OpenTTD source of the version that the game server runs.
2. Copy `tileserver.cpp` and `modtool.cpp` into its `src/` directory and apply the patch:
   `patch -p1 < openttd.patch`
3. Configure without SDL and link statically, so that the program runs on any distribution:

       cmake -G Ninja <source> -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
         -DCMAKE_EXE_LINKER_FLAGS=-static -DCMAKE_CXX_FLAGS=-march=x86-64-v2 \
         -DCMAKE_FIND_LIBRARY_SUFFIXES=.a -DLIBLZMA_LIBRARY_RELEASE=<path of liblzma.a> \
         -DCMAKE_DISABLE_FIND_PACKAGE_SDL2=ON -DCMAKE_DISABLE_FIND_PACKAGE_Allegro=ON \
         -DCMAKE_DISABLE_FIND_PACKAGE_Freetype=ON -DCMAKE_DISABLE_FIND_PACKAGE_Fontconfig=ON \
         -DCMAKE_DISABLE_FIND_PACKAGE_Harfbuzz=ON -DCMAKE_DISABLE_FIND_PACKAGE_ICU=ON \
         -DCMAKE_DISABLE_FIND_PACKAGE_CURL=ON -DCMAKE_DISABLE_FIND_PACKAGE_LZO=ON \
         -DCMAKE_DISABLE_FIND_PACKAGE_Fluidsynth=ON -DCMAKE_DISABLE_FIND_PACKAGE_OpusFile=ON

   The static libraries of zlib, liblzma and libpng are needed. CMake must report all three as found,
   otherwise saved games of the server cannot be loaded.
4. Put these files into `renderer/dist/`: `openttd` (stripped), `lang/english.lng` and in
   `baseset/` the OpenGFX files, `openttd.grf`, `no_sound.obs` and `no_music.obm`.
