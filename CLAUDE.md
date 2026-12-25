# Working on OpenTTDAdmin

* Changes are pushed directly to `main`.
* CLI, documentation, comments and changelog are in English. Every text of the web interface is in
  `src/web/static/i18n.js` in English and Czech.
* Every change of the application gets a new version: raise `VERSION`, describe it in `CHANGELOG.md`,
  run `tools/release.sh` and commit `release/` together with the change. Published versions are never replaced.
* The private release key belongs to the owner and must never get into the repository, a package, a log
  or a commit. Keep it outside the working directory and pass its path in `OPENTTDADMIN_RELEASE_KEY`.
* Signatures are checked by online updates only. `./install` and `./install --upgrade` never check
  them, so that a manual upgrade works even after the release key has been replaced.
* Database migrations in `src/store.go` are never edited once released, only added.
* Tests: `cd src && go vet . && go test .`
* `client/dist` and `renderer/dist` hold compiled OpenTTD. `build.sh` takes them from the newest package.
