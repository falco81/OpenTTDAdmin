# Third-party parts

OpenTTDAdmin itself is under the MIT License, see [LICENSE.md](LICENSE.md). It is delivered together
with parts of OpenTTD, which stay under the GNU General Public License, version 2
([LICENSES/GPL-2.0.md](LICENSES/GPL-2.0.md)). They are separate programs that OpenTTDAdmin starts or
serves to the browser.

Under the GPL, version 2:

| Part | Where | Source |
| --- | --- | --- |
| OpenTTD 16.0 for the browser | `web/game` in the package | [OpenTTD 16.0](https://github.com/OpenTTD/OpenTTD/tree/16.0) with the files in `client/` |
| OpenTTD 16.0 as the map renderer | `renderer` in the package | [OpenTTD 16.0](https://github.com/OpenTTD/OpenTTD/tree/16.0) with the files in `renderer/` |
| Changes to OpenTTD | `client/pre.js`, `client/shell.html`, `client/openttd.patch`, `renderer/` | here |
| OpenGFX graphics | inside both programs | [OpenGFX](https://github.com/OpenTTD/OpenGFX) |
| Names and descriptions of settings | `src/web/static/settings.json`, `tools/data` | generated from OpenTTD |
| Fonts OpenTTD Sans, Serif, Mono and Small | `src/web/static/fonts` | [OpenTTD-TTF](https://github.com/zephyris/openttd-ttf) |

Under other licenses:

| Part | Where | License |
| --- | --- | --- |
| Flags of countries from [flag-icons](https://github.com/lipis/flag-icons) | `src/web/static/flags` | MIT, see [LICENSES/flag-icons-MIT.txt](LICENSES/flag-icons-MIT.txt) |

The database of countries is not part of the package. The server downloads `user-country` of
[ip-location-db](https://github.com/sapics/ip-location-db), which is in the public domain (PDDL).

Libraries of the web service, each with its license in `src/vendor`:

* filippo.io/edwards25519 (BSD-3-Clause)
* github.com/coder/websocket (ISC)
* github.com/go-sql-driver/mysql (MPL-2.0)
* golang.org/x/crypto and golang.org/x/sys (BSD-3-Clause)
* github.com/pkg/sftp (BSD-2-Clause) and github.com/kr/fs (BSD-3-Clause)
