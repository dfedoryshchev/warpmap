# Changelog

All notable changes to this project are documented in this file.

## Unreleased

### Known limitations
- the README gains a "known limits" section collecting what `tests`, the MCP `tests` tool, `badge`
  and `agents -o` cannot see, each pointing at the command it concerns

### Added
- `badge <dir>` prints a shields.io endpoint json (`schemaVersion`, `label`, `message`, `color`) for
  the share of source files no test runs, the count `testgap` and the report's untested row use
  (a coverage report when one is found, else the files no test imports), and `-o FILE` writes it
  instead. The colour is `brightgreen` for none, `green` up to 10%, `yellow` up to 25%, `orange` up
  to 75% and `red` above that; a project with no source files is `lightgrey`. shields.io renders
  the badge from the json, warpmap generates no image
- the MCP server has a fifth tool, `tests`, the selection `warpmap tests` makes, for an agent
  harness to run only those tests between steps and the full suite before it hands back. It takes
  `dir` and either `files` or `base` (a ref, with `uncommitted` to add the working tree), and
  `ignore` patterns as the command's `--ignore`. The reply is the paths as text and, as
  `structuredContent`, `tests`, `via`, `total`, `fullSuite`, `reason`, `forced` and `deletedTests`;
  run the full suite is `fullSuite: true` with `reason` naming the files, not an error. A bad ref,
  or files and a base together, is a tool error and the server keeps answering. The command and the
  tool call one function, so they cannot disagree
- `agents <dir>` prints the top hotspots (`-n`, default 5) as a block for `AGENTS.md`: churn in the
  window, shipped dependents and whether a test runs each file, under a line asking for care, a test
  run and a local change. `-o FILE` writes it between `<!-- warpmap:begin -->` and
  `<!-- warpmap:end -->`, replacing only a block it wrote before and leaving every other byte of the
  file alone; a file with no block gets one appended, and a file with only one of the two markers is
  left untouched with exit 1. Writing an `AGENTS.md` that a `CLAUDE.md`, `.claude/CLAUDE.md` or
  `CLAUDE.local.md` in its directory or above shadows prints one stderr line saying Claude Code will
  not see the block by default and that an `@AGENTS.md` line in `CLAUDE.md` fixes it; `CLAUDE.md` is
  never edited
- `tests <dir> <file>...` prints the test files a change can break, one project-relative path per
  line in path order, with `N of M test files selected` on stderr: a test that is part of the
  change, or that imports a changed file directly or through others, type-only imports included.
  `-` reads the changed files from stdin, `--base <ref>` from `git diff --name-only <ref>...HEAD`,
  and `--uncommitted` adds the files changed since the last commit and the untracked ones; `--why`
  names the changed files each test reaches. A changed file the graph does not hold, a
  `<tool>.config.<ext>` or a deleted source file prints `run the full suite` naming it on stderr,
  nothing on stdout, and exits 3, unless `--ignore <pattern>` excuses it; a changed `conftest.py`
  selects every test under its directory
- `report --format sarif` prints warpmap's own findings as SARIF 2.1.0 for GitHub code scanning
  and other viewers: one run of tool `warpmap` at the running release, `automationDetails.id`
  `warpmap/`, one `note` result per maturity item that points at files (god module, import cycle,
  dead code, untested), the item's kind as `ruleId`, its `wm-` id under `partialFingerprints` and its
  files as project-relative locations. Findings read with `--sarif` are never written into it.
  `--format markdown|json` names the other two; `--json` stays, and with a different `--format` is a
  usage error (exit 2)
- `coverage --run` runs the project's own coverage command, then reads the report it wrote: the
  `coverage.command` line in `warpmap.json` through the platform shell, else a found command run as
  its own program (a `coverage` or `test:coverage` package script through `npm run`, the project's
  vitest or jest with the lcov and json reporters, `pytest --cov --cov-report=xml` when `pytest-cov`
  is named in the python config, else `coverage run -m pytest` then `coverage xml`). It runs only on
  `--run`: `coverage.command` picks the command but never starts it alone, and without `--run` a set
  key with no report gets one stderr line saying `--run` would run it; never from `collect`, the MCP
  tools or the action. The command is printed on stderr first and the suite's output goes to stderr;
  a failing suite's report is still read, with its exit code named; nothing is installed, and a
  missing program is named with the command that would have run; `--timeout` (default 30m) stops a
  hung suite
- `hazards <dir>` lists the top hotspots with churn in the window beside their shipped dependents,
  whether a test runs them and the commits naming an agent that changed them, never combined into a
  score; then the guardrails at the root (test files, CI, type and lint config), the instruction
  files (`AGENTS.md`, `CLAUDE.md`, `.cursorrules`, `.github/copilot-instructions.md`) with an
  `AGENTS.md` that Claude Code does not read by default named with the file that shadows it, and
  the agent footprint as a floor: commits whose author or `Co-authored-by` trailer is a listed
  agent address, how many changed a top hotspot, and why the count is "at least". `--json` prints
  the same; the report carries it as a lead signal and as `agent_hazards` in its json
- `coverage --hot` lists the hotspots, ranked as `hotspots` ranks them, that have churn in the
  window and lines that never ran, hottest first; `coverage --wide` lists the files shipped files
  depend on with lines that never ran, the most shipped dependents first. Each row prints its sort
  key (rank, score and churn, or the dependent count) beside the covered share and the line ranges,
  never one combined score; `--json` adds `hot` and `wide`. The report gains both as lead signals,
  each item under a `wm-` id, and as `exposure` in the json; without a coverage report they read the
  import edge, say so, and take `-untested` ids instead of `-uncovered`
- `coverage <dir>` prints what the project's coverage report says ran: lines and functions hit of
  those instrumented, then per file the covered share and the lines that never ran collapsed to
  ranges (`12-18, 40`), the most such lines first; `--from <file>` names the report, `-n` caps the
  rows and `--json` prints every file. A file the report names outside the analysed files, and an
  analysed source file it leaves out, each get their own line and stay out of the totals; a
  TypeScript file with nothing to run reads `types only`. stderr warns when the report was written
  before the latest commit to a file it covers. No report is exit 1 with the paths tried
- Coverage reports in two more formats, told apart by their content: istanbul's json coverage map
  (`coverage/coverage-final.json`) and Cobertura XML (`coverage.xml`, `cobertura.xml`), looked for
  after `coverage/lcov.info` and `lcov.info`. `testgap`, `risk`, the MCP tools and the report's
  untested row read any of the three, and the report's `never-ran` finding is named for the format
  it came from. A Cobertura file name is read against the first `<source>` that holds it, else
  against the project
- `report --deps <file>`, repeatable, reads what dependency tools wrote, telling the format from
  the content: CycloneDX and SPDX bills of materials (JSON) for the inventory, Grype and
  OSV-Scanner reports (JSON) for the advisories. Each advisory is a finding of its tool through the
  findings seam, with the advisory id as its rule id, the package in its message, the lockfile as
  its place and the fixed version as its recommendation. A new `dependencies` section lists the
  inventory, every component once with a count per ecosystem, and the vulnerable packages with
  their advisories counted by severity, one vulnerability two scanners report under different ids
  counted once; the json carries it as `dependencies`, the full component list included. A file in
  none of the four formats is named under the limitations; a missing file is a usage error
  (exit 2). Without `--deps` the report is unchanged
- `report --sarif <file>`, repeatable, reads SARIF 2.1.0 logs through the findings seam: each run
  is a source named by its tool, each result a finding with its rule id, message, a severity from
  its level (or its rule's default) and its locations made project-relative; `pass` and
  `notApplicable` results are left out and snippets are dropped from `raw`. The lead signals gain
  the scanner findings that point into one of the top ten hotspots, hottest file first, as
  `findings_in_hotspots` in the json. A log that cannot be read is named under the limitations;
  a missing file is a usage error (exit 2). Without `--sarif` the report is unchanged
- `--commits N` next to `--months` on every command that reads churn: the window is the latest N
  non-merge commits that touched the project, however old, instead of the last N months. A repo
  that goes quiet no longer loses its ranking as the date moves. The stderr window line reads
  `churn: latest 74 commits, since <date of the oldest>`. The default stays 6 months, and giving
  both flags is a usage error (exit 2)
- `hotspots --by-package` ranks each package of a workspace monorepo on its own scale. The
  project-wide score is normalised against the busiest file anywhere, so one active package
  pushed every other package's files toward 0 and out of the top rows. Packages come from the
  root `package.json` `workspaces` (list or yarn's `packages` object) and `pnpm-workspace.yaml`,
  `!` exclusions included; each heading gives the package's file count and churn, `-n` caps the
  rows per package, and `--json` prints `packages` in place of `hotspots`. A project that is not
  a workspace prints the plain ranking and says so on stderr. Python workspaces are not read
- `testgap` and `risk`, on the command line and over MCP, read an lcov report when the project
  has one at `coverage/lcov.info` or `lcov.info`: a file is tested when a line or function of it
  ran under the suite, so a file reached through a barrel no longer reads untested. Without a
  report, or with one that cannot be read or names none of the analysed files, the import edge
  stays, and a stderr line says which was used; `testgap --json` carries it as `tested_by`.
  `report` reads the same file through the findings seam and adds an `lcov` `never-ran` finding
  for the files none of whose lines ran
- Findings take one shape whichever tool produced them: `source_tool`, `rule_id`, `severity`,
  `message`, `locations` (file and, when there is one, line) and the tool's own record as `raw`.
  `report` reads another tool's output through this seam: ingested findings land in the findings
  register, keep their tool's rule id and get no warpmap `id`, while warpmap's own measurements
  sit in the maturity section; a source that cannot be read is named under the limitations as
  `unread_sources` and makes the coverage `partial`. The json keeps `kind`, `detail` and `files`
  beside the new fields
- `report` opens with the scope of the run and its limitations, in markdown and as `scope` and
  `limitations` in the json. The scope pins the commit read (and says when the tree had
  uncommitted changes), the release, the churn window, and a sha256 over the analysed files a
  client can recompute with `sha256sum`; it says no network call was made, and gives a coverage
  word (`complete`, `partial`, `unavailable`) with the checks that could not run named in
  `unsupported_rule_ids`. The limitations are counts from the run: files parsed by extension,
  source files in languages the graph does not parse, import specifiers resolved and dropped
  (and how many of the dropped were relative), and type-only edges
- Every finding carries a stable `id`, `wm-<kind>-<hash>` over its kind and files, the same on
  any machine, so a later run can be checked against an earlier one finding by finding
- `hotspots`, `ownership` and `testgap` take `--json`, one shape per command, with
  project-relative paths. A `hotspots` row carries `loc` beside `complexity`, and the top level
  names which measure produced the complexity (`cx` or `ccn`)
- README: how to read the dashboard - what colour can and cannot say next to size, why its
  scale does not compare across projects or runs, what a directory's area is, and that tests
  are left off the map
- `report` leads with the hotspots one person holds: of the top ten, the files whose leading
  author made more than half of the commits, with that person's share. The json carries the same
  rows as `held_by_one`, and `window_authors`
- `examples/untangling-a-legacy-module.md`: hotspots, trace, risk, god, coupling and ownership
  on one module before it is split, against a public library at a pinned commit
- `examples/blast-radius-before-a-refactor.md`: trace and risk at the parent of two merged
  refactor pull requests in a public library, checked against what each one changed
- `diff` lists the modules (directories, for now) that started importing each other since the
  baseline, each pair with the first import behind it, ranked by how many shipped files depend
  on the target. A new pair between two existing modules is a `WARN` (exit 0, exit 1 with
  `--fail-on warn`); a pair whose imports name only types, or that touches a directory new since
  the baseline, is listed and does not warn. The snapshot keeps every import (project-relative,
  sorted, the type-only ones apart) to make this possible; a snapshot saved by an older version
  has none, so `diff` says so on stderr until `baseline --force` replaces it. The Action's
  comment headline names which warning it was

### Changed
- `report` measures god modules, import cycles and dead code in a maturity section of its own,
  after the findings and apart from them, with two more rows: the untested share (from the lcov
  report when there is one, the import edge otherwise) and the type-only edge share. Each row is a
  count, how it was measured, and the files behind it under `wm-<kind>-<hash>` ids, with no score
  and no severity; a row that found nothing reads `none`. The json carries it as `maturity`, and
  `findings` now holds only what other tools found. The god-module, cycle and dead-code ids are
  unchanged; `untested` and `type-only-edges` join `unsupported_rule_ids` when nothing was parsed
- `diff` has a second tier: complexity growth is `verdict: WARN` and exits 0, while a new cycle,
  god module or dead file is still `RISK UP` and exits 1. The complexity term is weighed by
  magnitude, `net complexity` on the summary line (what the shipped files gained, less what they
  lost and the scores of removed files), instead of comparing how many files moved each way, so
  one file growing by hundreds against two shrinking by one no longer reads `ok`. `--fail-on warn`
  makes a warning exit 1. The Action takes the same `fail-on` input and reports `ratchet=warn`
- Import cycles leave type-only imports out (`import type`, `export type ... from`, and a braced
  list where every name is marked `type`), since the compiler erases them. The edge stays in the
  graph, marked `TypeOnly` in `analyze --json` and dashed in `analyze --dot`. Cycle counts in a
  snapshot saved by an older version read higher, so run `baseline --force` once after upgrading
- `trace` counts shipped dependents apart from tests: the first line carries both counts, the
  shipped files are listed first and the tests after a `tests:` line. `risk` prints `shipped=`
  beside each `blast=` and on the combined line. The MCP `trace` and `risk` tools answer the
  same way. The verdict still weighs the whole blast radius against `thresholds.blast`
- `ownership` prints one line, `one author across the window: every file has a bus factor of 1`,
  instead of a row per file when one person made every commit in the window; `report` says the
  same in its lead signals. `ownership --json` keeps every row and adds `window_authors`
- `diff` now says `RISK UP` and exits 1 when the change adds dead code. The orphan count was
  printed on the line above the verdict but never counted in it, so a change that left a file
  with no importers still read `ok`. It is a net count, and entry points never count as dead
  code.

### Fixed
- Churn read from a shallow clone looked like history. The oldest commit of a clone made with
  `--depth` has no parent to diff against, so git lists every file it holds as changed: at depth
  1, the default of `actions/checkout`, every file reads churn 1 and the ranking is complexity
  under a churn column that means nothing, with nothing said. When the window reaches the commit the clone was cut at,
  the stderr churn line on every command that reads churn now says the counts come from a shallow
  clone and that `git fetch --unshallow` reads the full history, and so does the report's `churn`
  scope line, with `shallow_clone` set in the json's `churn_window`. A clone deep enough that the
  cut sits below the window is not flagged
- A repo someone handed over could point git at a network share. Its `commondir` or
  `objects/info/alternates` can name `\\host\share\...` (and its `.git` file can too, which Git
  for Windows refuses from 2.55.0 unless `safe.directory` allows the repo), and on Windows git
  opens that path when warpmap reads the file list or the history, which makes Windows sign in
  to the host with the user's account. warpmap now reads those files itself before starting git and, when one names a network
  path or an absolute path outside the repository, runs as it does on a folder with no git and
  says on stderr, once per repository, which file named what. Relative paths, as submodules
  write them, keep working; a linked worktree whose `.git` file holds an absolute path is now
  read without git
- `analyze --dot` drew only the files that appear in an edge, so a project reporting
  `4 files, 1 import edges` rendered two nodes and a mostly unconnected codebase looked like a
  small clean one. It now declares every file as a node, sorted by path, before the edges.
- A re-export barrel is not a god module. A ts or js file whose statements are all
  `export ... from` or `export * from` (comments and blank lines aside) only forwards its
  folder, so its edges no longer rank it as a hub; `god` leaves it out and prints how many it
  left out, and the report finding and the `baseline` / `diff` count use the same rule. A file
  that re-exports and also holds code of its own is still ranked. A snapshot saved by an older
  version counts more god modules, so it only reads lower after upgrading and never trips the
  gate.
- `dead` no longer lists files a tool loads by name or a runner sets up. Tool configs
  (`*.config.ts`, `.mts`, `.cts`, `.js`, `.mjs`, `.cjs`), files under a test directory
  (`tests/`, `test/`, `__tests__/`, `e2e/`) and a Python package's `__init__.py` and
  `__main__.py` are entry points, in `dead`, `report` and the `diff` dead-code term alike. The
  test-directory rule is now one predicate shared with `testgap`. A snapshot saved by an older
  version counts more dead files, so it only reads lower after upgrading and never trips the
  gate. Data a test reads from disk is not an import, so such files (fixture sources copied
  into a temporary workspace) still list
- `diff` no longer counts a test file that grew as the code getting worse. Test files are left
  out of the complexity term and printed on their own line (`N test files grew`), so adding tests
  cannot trip `RISK UP`
- `diff` no longer says `RISK UP` when a file is only moved or renamed. The snapshot keys files by
  path, so the moved file read as a new one and tripped the complexity term; a removed file and a
  new one with the same score now pair off as a move
- `trace` and `diff` print the same output on every run of the same tree. `trace` lists the
  dependents in path order; `diff` breaks ties between files that moved by the same amount on
  the path, and pairs a moved file the same way each time, so the Action no longer re-posts a
  changed comment for an unchanged pull request
- The internal complexity measure (`cx`) no longer counts comments. Comment lines added to the
  line count and a branch word in prose ("if the value is empty") added a branch, so a
  well-commented file ranked as riskier. `//` and `/* */` are left out in TS and JS, `#` and
  docstrings in Python; a comment marker inside a string literal stays code. Every `cx` in a
  snapshot saved by an older version reads higher, so run `baseline --force` once after upgrading
- `risk` and `testgap` no longer call a file tested when tests only `import type` it. The
  compiler erases that import, so the suite never runs the file; it is tagged `types only,
  checked by the compiler` instead, in both commands and in `testgap --json` (`types_only`). The
  MCP `testgap` tool leaves such files out of its list
- `testgap` prints `direct=` beside `blast=`, the shipped files that import the file itself, and
  breaks a tie in blast on it, then on the path. On a project that re-exports through barrels many
  files share one blast radius, and the order among them was the walk's
- The GitHub Action's pull request comment no longer carries `diff`'s notes about what it could
  not measure ("per-function: unavailable ... with lizard on PATH"), which a reader of the comment
  cannot act on. They stay on stderr and so in the job log
- Churn, and the change coupling built on it, read file names exactly as git stores them. git
  quoted a path holding a non-ASCII byte, `"` or `\` (`src/caf\303\251.ts`), so such a file read
  churn 0 and dropped out of coupling; and a rename with no shared directory or name
  (`lib/old.ts` to `src/new.ts`) counted under `lib/old.ts => src/new.ts` instead of the new name

## 0.2.0 - 2026-10-28

### Added
- `warpmap.json` in the analysed directory: `ignore` globs that add to the built-in skip list,
  and `thresholds.blast` for where `risk` starts calling a change risky. A malformed file stops
  the command instead of being guessed around
- A GitHub Action that baselines the pull request's base commit, runs `diff` and `risk` against
  the branch, and writes the result as one pull request comment that later pushes edit
- `dashboard`: the hotspot ranking as a treemap on one self-contained html page (`-o` to write
  it to a file)
- `report --json`: the same audit as json, for a reader that is a program
- tsconfig `baseUrl` / `paths` aliases resolve in the import graph (`extends` chains are not
  followed)
- README: an install section and a first-audit walkthrough, the configuration file, the GitHub
  Action, driving warpmap from an agent over MCP, and what talks to the network
- `examples/worked-audit.md`: the audit loop run end to end against a real project
- `examples/agent-parks-a-hot-edit.md`: an agent that checks `risk` before an edit and hands a
  risky change to a person, with warpmap's output as the reason
- `hotspots` and `ownership` take cyclomatic complexity from `lizard` when it is on `PATH`
  (its `--csv` output, summed over each file's functions, printed as `ccn=`), and the internal
  measure (`cx=`) otherwise. A line on stderr names which one produced the numbers, and says so
  when lizard is there but fails. The binary still has no dependencies; lizard is optional
- `risk` and `testgap` as MCP tools. `risk` takes `dir` and a `files` list and answers with the
  text `warpmap risk` prints, verdict included, under the project's `thresholds.blast`;
  `testgap` lists up to ten untested files, widest blast radius first, as the path, two spaces,
  then the count
- Every command that ranks by churn prints how many commits its window holds on stderr, and
  warns under 20, where churn differences are mostly noise, or when it ranked by complexity
  alone. `--months` sets the window, 6 by default. The MCP tool text is unchanged; the line goes
  to the server's stderr
- `collect <dir> -o <folder>`: the analysis written to one new or empty folder for the person who
  ran it to read and send on: `report.json` and `analyze.json` (what `report --json` and
  `analyze --json` print), `tools.txt` (each tool's version, or `absent`), and the findings of
  gitleaks (`--redact`), lizard and jscpd when they are on `PATH`. Those three keep only listed
  fields: no matched text, duplicated code, signature, author, email or commit message goes in.
  A missing tool is listed, never fatal, and nothing is sent anywhere

### Changed
- `brief` lists the dependents it shows in alphabetical order, and its label says how many of
  the total it shows
- The MCP `trace` tool answered with the count alone; it now follows the count with every
  dependent on its own line, relative to `dir` and in alphabetical order
- `hotspots` and `ownership` rank Go, C#, Java, Ruby, Rust, PHP, Swift, Kotlin, Scala and C/C++
  files as well as TypeScript, JavaScript and Python. They read only the parsed languages before,
  so on a Go or C# repository the ranking was a stray config file or nothing. The import graph
  and the commands built on it still read only TypeScript, JavaScript and Python, and `_test.go`
  files count as tests
- `god` lists only files whose fan-in + fan-out is 20 or more, the line the report's god-module
  finding and the `baseline` / `diff` count already used, and says so when no file reaches it.
  It ranked every file before, so it could name a god module the report and the ratchet did not
  count. `--all` gives the old ranking
- `report`'s cycle and dead-code findings gave a count alone, so acting on one meant running
  `cycles` or `dead` by hand. Each finding's detail now names its files, relative to the project:
  the cycle in import order, the dead code in path order, the first ten and then `and <n> more`.
  `report --json` carries the same detail plus a `files` list on every finding, god modules
  included, that holds every file

### Fixed
- `baseline` overwrote `.warpmap/baseline.json` without a word, so running it again on a worse
  tree moved the comparison point and every later `diff` passed. It now exits 2 when a snapshot
  exists, saying when that one was saved; `baseline --force <dir>` replaces it on purpose. The
  GitHub Action snapshots a throwaway export of the base commit and passes `--force`
- tsconfig `paths` aliases were dropped when warpmap ran from inside a package whose
  `tsconfig.json` sits in a parent directory (`analyze .` from `packages/app`): the lookup never
  went above the directory it was given. It now climbs to the repository root (the directory
  holding `.git`), or the filesystem root outside a repository, so a package gives the same alias
  edges from its root and from a subdirectory
- `trace` and `risk` accepted a file that is not in the graph: `risk . missing.ts` printed
  `blast=0`, `verdict: manageable` and exited 0, so a mistyped or renamed path passed the
  check. Both now name the file on stderr and exit 2, and the MCP `trace` and `risk` tools
  answer an error result. `risk --skip-missing` assesses the files the graph holds and names
  the others on stderr; the GitHub Action passes it, so a pull request that changes a file under
  an ignored path is not failed by it
- `hotspots`, `trace`, `dead`, `cycles` and `god` printed files as walked (`..\proj\src\a.ts` on
  windows) while `testgap` printed them relative to the project; they now name a file relative
  to the project, with forward slashes
- `analyze --json` and `--dot` encoded the walked path, including an absolute one; they now use
  the same project-relative names
- A flag written after the directory was silently ignored and the command ran with its
  defaults. Flags are now read wherever they are written, so `report . -o audit.md` and
  `report -o audit.md .` are the same command; an explicit `--` still ends the flags
- `dashboard` drew a directory label on top of its children when the tree nested deeply
- A `.js` or `.jsx` specifier naming a TypeScript source (the NodeNext / ESM style) resolved to
  nothing; it now resolves to the `.ts` or `.tsx` file, ahead of any compiled `.js` beside it
- The walk read Python virtual environments and build caches as project source, so installed
  packages turned up in `dead` and one large bundle could flatten the whole `hotspots` ranking.
  `.venv`, `venv`, `__pycache__`, `.tox`, `.next`, `.nx` and `.turbo` are now skipped by default
- `testgap`, `risk` and `brief` matched the test directories (`tests/`, `__tests__/`, `e2e/`)
  against the walked path, so a top-level `tests/` went unseen when the project was named `.`,
  and every file counted as a test when the project itself sat under a directory of that name.
  They now match the path relative to the project
- `ownership` and `brief` reported `authors=0` for every file when the project was named by a
  relative path, which reads as no owner at all; they now ask git about the path relative to the
  project, so the count matches the absolute spelling
- `hotspots` ranked test files alongside the code, so on a well-tested project the top of the
  list was the test suite, and one long test file set the scale every other score was read
  against. Test files (the ones `testgap` treats as tests) are now left out of the ranking, and
  so out of `ownership`, `brief`, `dashboard`, `report` and the MCP `hotspots` tool, which read
  the same ranking
- The MCP `hotspots` tool printed each line score first, so a client that reads the first field
  as the file and the last as the score skipped every line and got an empty ranking with no
  error. Each line is now the path, two spaces, then the score. The path was also the walked one,
  absolute when `dir` was, with backslashes on windows; it is now relative to `dir` with forward
  slashes, which is the `file` that `trace` takes with the same `dir`. The command line
  `hotspots` table is unchanged
- Python imports resolved only in the relative form (`from .mod import x`), so absolute
  `from pkg.mod import x` and every `import pkg.mod` were missing from the graph, along with
  everything built on it. Both now resolve to the project's own files, in a `src/` layout and
  in a package without `__init__.py` too; a name with no file in the project, like an
  installed package or the standard library, still adds no edge. `from pkg import mod`
  now points at `pkg/mod.py` when `mod` is a submodule rather than at `pkg/__init__.py`,
  which in a package whose modules did `from . import sibling` had shown up as import cycles
  through `__init__.py`
- The walk skipped only its own short list of directories, so anything else `.gitignore`
  drops - a virtual environment under another name, a tool cache, generated output - was read
  as source; on one Python repository with 516 tracked source files it read 6,266. Inside a git
  repo the file list now comes from `git ls-files` (tracked, plus untracked files `.gitignore`
  does not drop), with the built-ins and `warpmap.json` still applied on top. A nested repo or
  submodule is listed by its own git under its own `.gitignore`, and a folder no repo covers,
  such as a code drop or a folder of checkouts, is still walked, with any repo found in it
  listed the same way. Churn and ownership are read from the repo that holds each file, so a
  folder of checkouts and a nested repo no longer rank every one of their files at churn 0 with
  no authors
- With no churn anywhere - no git, or a repo whose last commit is older than the window - every
  hotspot scored 0.000 and the table kept walk order, so the most complex file could sit last
  with nothing to say the ranking was empty. The score is now complexity alone in that case, in
  `hotspots`, `ownership`, `brief`, `report`, `dashboard` and the MCP `hotspots` tool
- Pointed at a directory below the repo root, churn missed every file, because git names a
  changed file from the root and the lookup used the path from the directory. Churn is now read
  from that directory's own changes, named relative to it
- `ownership` and `brief` counted every distinct author name as a separate person, so one
  person who committed under several spellings raised the author count and could hide a bus
  factor of 1. Authors are now read through the repo's `.mailmap`, and commits sharing an email,
  or a name up to case, count once. Different names with different emails and no `.mailmap`
  line joining them still count separately
- A `tools/call` on a directory whose `warpmap.json` is malformed ended the MCP server, so the
  client lost the session and got no reply to that call or any later one. The call is now
  answered with the error as its text and `isError` set, and the server keeps running
- Python tests and TypeScript type tests did not count as tests: `test_*.py`, `*_test.py`,
  `conftest.py`, `*.test-d.ts` and files under `test/` or `__typetest__/` were missed, so on a
  Python package every file came out untested, and type-test files turned up in `dead` while
  the files they check stayed untested. They now count as tests in `testgap`, `risk`, `brief`
  and the `hotspots` ranking, and `dead` no longer lists a file named as a test
- The analysed repository's own `.git/config` could make warpmap's git calls start a program
  it names: a `core.fsmonitor` hook ran on every file listing, and with `log.showSignature` set,
  `gpg.program` ran for each signed commit `hotspots` and `ownership` read. On a checkout handed
  over by someone else that is their program running on your machine. Every git call now turns
  both off on the command line, which outranks the repository's config, skips optional locks,
  and sets `GIT_NO_LAZY_FETCH=1` so a partial clone does not fetch from its remote

### Deprecated
- `explain` will be removed in 0.3.0. `brief` and `mcp` already hand an agent the facts to
  narrate, and it is the one command that talks to a server

### Known limitations
- Imports are still extracted with regular expressions rather than a parser
- Package specifiers are skipped, as are aliases that come only through a tsconfig `extends`
  chain
- Python resolves an absolute import only under the source roots warpmap can see from the
  files (the parent of each top-level package, the deepest directory holding every analysed
  file and its `src/`, and a script's own directory); paths added at run time through `sys.path` or `importlib` are not
  followed
- TypeScript / JavaScript / Python only

## 0.1.0 - 2026-08-02

### Added
- Dependency graph for TypeScript / JavaScript / Python, resolving relative imports to files
  on disk (`analyze`, with `--json` and graphviz `--dot` output)
- Churn from git history, a complexity proxy, and the churn x complexity ranking (`hotspots`)
- Blast radius of a file, with a hop limit (`trace --depth`)
- Structural findings: orphans (`dead`), import cycles (`cycles`), high fan-in/out (`god`)
- Ownership and bus factor from git history (`ownership`)
- Untested files ranked by blast radius (`testgap`)
- Markdown audit report with a severity + recommendation findings model (`report`)
- The ratchet: a baseline snapshot in `.warpmap/baseline.json` (`baseline`) and a
  better-or-worse comparison that exits non-zero on regression (`diff`)
- Change risk for the files you are about to touch (`risk`)
- Agent context pack for a single file (`brief`)
- Hotspot narration through an LLM, with a deterministic offline fallback (`explain`)
- MCP server over stdio, exposing hotspots and trace to an agent (`mcp`)

### Known limitations
- Imports are extracted with regular expressions rather than a parser, so unusual forms
  (a specifier built at runtime, for instance) can be missed
- Only relative specifiers resolve; path aliases and package specifiers are skipped
- Markdown is the only report format; there is no config file and no CI action yet
