# warpmap

map a codebase before you change it.

warpmap is a Go CLI that makes a legacy or complex codebase legible and safe to change - for
humans and for the AI agents working on it. it builds a dependency graph, ranks the risk, and
guards changes against a baseline. extracted and sanitized from a private production toolkit
i have used on real codebases since 2025.

## install

```
go install github.com/dfedoryshchev/warpmap@latest
```

or from a clone, `go build -o warpmap .`. pure Go standard library - no runtime dependencies,
one static binary, nothing to configure. one optional external tool widens what it measures:
with [lizard](https://github.com/terryyin/lizard) on your `PATH` (`pip install lizard`; warpmap
reads its `--csv` output as of lizard 1.24.0), `hotspots` and `ownership` take cyclomatic
complexity from it, in every language they rank. without it the internal measure runs, and
nothing else changes. check it landed:

```
$ warpmap version
warpmap 0.2.0
```

`warpmap help` lists every command.

## your first audit

point it at a repo you did not write and work from the project root. churn comes out of
`git log`, so the directory should be a git checkout - without history there is no churn, and the
ranking falls back to complexity alone and says so. a folder that holds several checkouts works
too, and so does a repo with nested repos or submodules: each repo is read with its own history
and its own `.gitignore`. a directory below the repo root works as well: only the commits that
touched it count.

the numbers below are from a small sample project, so they are small. the shape is the point.

start with the size of the thing:

```
$ warpmap analyze .
8 files, 7 import edges
```

then ask what to be careful with. `hotspots` ranks by churn x complexity - the files that keep
changing AND are hard to read:

```
$ warpmap hotspots .
complexity: internal (cx = lines of code + 3 x branch keywords); lizard on PATH gives cyclomatic complexity instead
1.000  churn=5   cx=25   src/store/session.ts
0.360  churn=3   cx=15   src/api/client.ts
0.096  churn=2   cx=6    src/ui/Widget.tsx
0.072  churn=1   cx=9    src/util/format.ts
```

churn is how many commits touched the file in the last 6 months; `--months 24` reads further
back, on every command that ranks by churn. `--commits 74` reads the latest 74 commits instead,
however old, so a repo that goes quiet keeps its ranking as the date moves; the window line then
reads `churn: latest 74 commits, since <date of the oldest>`. give one of the two, not both: both
is a usage error (exit 2). with a commit count, each nested repo is capped on its own. cx is a structural proxy -
lines of code plus three for each branch keyword - not cyclomatic complexity. comments are left
out of both counts (`//` and `/* */` in TS and JS, `#` and docstrings in Python), so a
well-commented file does not read as riskier, while a string literal counts as code. the score is normalised
against the worst churn and the worst complexity in this run, so it ranks files within one
repo and means nothing between two. test files are left out of the ranking (the same test-file
rule `testgap` uses), so a long, busy test suite does not crowd out the code it tests. a test
is a file named `*.test.*`, `*.spec.*`, `*.test-d.*`, `*.spec-d.*`, `*_test.go`, `test_*.py`, `*_test.py` or
`conftest.py`, or any file under a `test/`, `tests/`, `__tests__/`, `__typetest__/` or `e2e/`
directory.

the first line goes to stderr and names the measure behind the complexity column. with lizard
on your `PATH` it reads `complexity: lizard` and the column is `ccn`: lizard's cyclomatic
complexity, summed over the functions in each file, so a file with no functions scores 0. the two
are different numbers, so a ranking taken with one does not compare with a ranking taken with
the other; if lizard is on your `PATH` but fails, the line says so and the internal measure runs.

a second stderr line counts the commits the churn column rests on,
`churn: <n> commits in the last 6 months`, on every command that ranks by churn. under 20 commits
it adds a warning: on a window that thin, churn 2 against churn 3 is chance, and the normalised
score hides how few commits it came from, so widen the window with `--months` or read the ranking
as complexity first. when no ranked file has churn at all - no git, a zip download, a repo whose
last commit is older than the window - the score is complexity alone and the line says
`ranked by complexity alone`. in a shallow clone (`git clone --depth`, or `actions/checkout`
without `fetch-depth: 0`) the oldest commit has no parent to diff against, so git counts every
file the project holds as changed in it; when the window reaches that commit the line says
`from a shallow clone` in place of the other warnings, and `git fetch --unshallow` gives it the
history to read.

churn needs no parser, so `hotspots` and `ownership` rank Go, C#, Java, Ruby, Rust, PHP, Swift,
Kotlin, Scala and C/C++ files as well as TypeScript, JavaScript and Python (`_test.go` files count
as tests).

before you touch the top file, find out what it drags with it:

```
$ warpmap trace . src/store/session.ts
3 files depend on src/store/session.ts (2 shipped, 1 test)
  src/store/index.ts
  src/ui/Widget.tsx
  tests:
    tests/session.test.ts
```

the shipped files come first: a test that imports the file is where a change shows up, not where
it ships, and in a well-tested library the tests can outnumber the shipped dependents ten to one.
`risk` prints the same split as `shipped=` beside each `blast=`.

and where the tests are not:

```
$ warpmap testgap .
6 untested files; the riskiest (highest blast radius) first - test these before you change them:
  blast=5    direct=1   src/api/client.ts
  blast=4    direct=2   src/api/index.ts
  blast=4    direct=2   src/util/format.ts
```

`blast` is everything downstream; `direct` is how many shipped files import the file itself, and
it breaks a tie in blast, which on a project that re-exports through barrels is common. a file
that tests import only with `import type` is not run by the suite, but the compiler checks it, so
it is neither tested nor untested: it is listed with the tag `(types only, checked by the
compiler)`, and `risk` gives it the same tag instead of `tested`.

on its own, "tested" means a test imports the file. that is structural: a file the suite reaches
through a barrel reads untested, and a file a test imports but never calls reads tested. when
your own test run has written a coverage report, `testgap` and `risk` read it instead: a file is
tested when the report says at least one of its lines or functions ran. warpmap looks for one at
`coverage/lcov.info`, `lcov.info`, `coverage/coverage-final.json`, `coverage.xml` and
`cobertura.xml`, in that order, and tells the format from the content: lcov, istanbul's json
coverage map (what nyc, jest, vitest and c8 write as `json`) or Cobertura XML (what coverage.py,
pytest-cov and istanbul's `cobertura` reporter write). warpmap reads the report; only
`coverage --run` runs your suite (see below). paths in the report can be absolute or relative to the project, with or without a leading
`./`; a Cobertura file name is read against the first `<source>` directory that holds it, and
against the project when none does, so a report written on a CI runner still lines up.
the first stderr line says which one was used,
`tested: a line ran under the suite, read from coverage/lcov.info` or
`tested: a test imports the file (structural; ...)` with the reason, which includes a report
that cannot be read and one whose paths name none of the analysed files (written on another
machine, say); in both cases the import edge is used. a file the report leaves out counts as not
run. `testgap --json` names the source as `tested_by`, the report's path or `imports`.

`warpmap coverage .` prints what that report holds: lines and functions that ran of those it
instruments, then per file the covered share and the lines that never ran, collapsed to ranges,
the files with the most such lines first:

```
$ warpmap coverage .
lines: 3 of 12 ran (25.0%)
functions: 1 of 2 ran (50.0%)
3 files in the report, the most lines that never ran first:
  covered=20.0%  uncovered=8    src/a.ts  never ran: 12-18, 40
  covered=50.0%  uncovered=1    src/b.ts  never ran: 2
  src/types.ts  (types only, checked by the compiler)
1 file in the report is outside the analysed files, not in the totals: ../elsewhere/x.ts
1 analysed source file is not in the report, not in the totals: src/c.ts
```

a share is floored to a tenth of a percent, so `100.0%` means every line ran. a TypeScript file
with no line or function to run reads `types only` rather than 0%; another file with none reads
`no lines to run`. a file the report names that is not among the analysed files (outside the
project, or in a language the graph does not read) gets its own line, and so do the analysed
source files the report leaves out, tests left out of that count; neither is in the totals.
`--from <file>` reads that report instead of looking for one, `-n` caps the file rows (default 15,
0 for all), and `--json` prints `from`, `format`, `lines` and `functions` (each a `hit` and a
`found`), `files` (every one, each with its `file`, `lines`, `functions`, `uncovered` as ranges and
`"types_only": true` where it applies), `outside` and `unreported`. stderr names the report read,
and warns when the report file was last written before the latest commit to a file it covers (by
the file's modification time; a copied report carries the copy's). exit codes: 0 with a report, 1
when there is none (stderr names the paths tried), when it cannot be read, or when it names none of
the analysed files; 2 when `--from` names a file that is not there.

a percentage on its own does not say where the gaps are. `--hot` and `--wide` put the report next
to what warpmap already ranks, and print those lists in place of the per-file one:

```
$ warpmap coverage . --hot --wide
lines: 14 of 16 ran (87.5%)
functions: 0 of 0 ran (-)
hot files with lines that never ran, the hottest first:
  #2   0.333  churn=2   covered=75.0%  src/b.ts  never ran: 2
  #3   0.008  churn=1   covered=50.0%  src/dep.ts  never ran: 1
wide-reach files with lines that never ran, the most shipped dependents first:
  shipped=2   covered=50.0%  src/dep.ts  never ran: 1
```

`--hot` walks the `hotspots` ranking (the same files, churn window and complexity measure, `--months`
and `--commits` included) and keeps the files with churn in the window and at least one line that
never ran; `#2` is the file's place in that ranking, so a hottest file whose every line ran is not
listed and the next one is. `--wide` takes each shipped file at least one shipped file depends on,
directly or through others (the blast radius `trace` and `testgap` count, tests left out), and keeps
those with a line that never ran, the most dependents first, then the most such lines. a file
the report leaves out is on neither list, since there are no lines to name; an analysed source
file of that kind is on the `not in the report` line. each list prints its own sort key beside the covered share and the two
are never combined into one score. `-n` caps each list, and `--json` adds `hot` (each with `rank`,
`file`, `score`, `churn`, `complexity`, `lines` and `uncovered`) and `wide` (each with `file`,
`shipped`, `lines` and `uncovered`) to the json, only when asked for.

with no report yet, `--run` runs the project's own coverage command first and then reads what it
wrote. running a suite runs the project's code, so warpmap never does it on its own: only
`coverage --run` does, whatever `warpmap.json` says, since that file comes with the repo you point
warpmap at. without `--run`, a `coverage.command` and no report get one stderr line saying `--run`
would run it, and nothing starts. `collect`, the MCP tools and the github action never run it. the command is printed on
stderr before it starts, and the suite's own output goes to stderr too, so stdout stays the
summary (or the json):

```
$ warpmap coverage . --run
coverage: running npm run coverage (the package.json script "coverage")
...the suite's own output...
coverage: read from coverage/lcov.info (lcov)
lines: 4 of 6 ran (66.6%)
functions: 2 of 3 ran (66.6%)
2 files in the report, the most lines that never ran first:
  covered=60.0%  uncovered=2    src/cart.ts  never ran: 9-10
  covered=100.0% uncovered=0    src/price.ts
```

the command is the first of these that applies:

- `coverage.command` in `warpmap.json`, run as one line through the platform shell (`sh -c`,
  or `cmd /d /s /c` on windows)
- a `coverage` script in `package.json`, else a `test:coverage` one: `npm run <script>`
- `vitest` in the package's dependencies or dev dependencies:
  `node_modules/.bin/vitest run --coverage --coverage.reporter=lcov --coverage.reporter=json`
- `jest` there: `node_modules/.bin/jest --coverage --coverageReporters=lcov --coverageReporters=json`
- a python project (`pyproject.toml`, `setup.py`, `setup.cfg`, `pytest.ini`, `tox.ini`,
  `requirements*.txt` or `conftest.py` at the root) that names `pytest-cov` in one of those files
  or `Pipfile`: `pytest --cov --cov-report=xml`
- any other python project: `coverage run -m pytest`, then `coverage xml`

a found command runs as its own program with its arguments, never through a shell. warpmap
installs nothing: when the program is not on `PATH` (or not under `node_modules/.bin`), it says
which and prints the command it would have run, and exits 1. a suite that fails still writes its
report, so the report is read and stderr names the exit code (`npm run coverage exited 1; reading
the report it wrote`); exit 1 when the command wrote no report, or did not rewrite the one found.
`--timeout` stops the command after that long (default `30m`, `0` waits for it) and exits 1
without reading anything; on linux and macos the whole process group goes, on windows only the
process warpmap started. `--run` and `--from` do not go together (exit 2).

that is the whole audit loop: what is risky, what depends on it, what is untested.
`warpmap report . -o audit.md` writes the same findings to one markdown file you can hand
to someone else. flags read the same wherever you put them, so
`warpmap report -o audit.md .` is that same command; an explicit `--` still ends the flags,
for a file whose name starts with a dash.

`warpmap report . --json` prints that same audit as json instead - the same counts, the same
findings, the same ranking - for a reader that is a program. `-o` writes it to a file the way
it does for markdown.

```
$ warpmap report . --json | head -4
{
  "files": 8,
  "edges": 7,
  "scope": {
```

both formats open with the scope of the run and its limitations, ahead of anything they qualify.
the scope pins what was read: the project, the commit (`HEAD` of the repo you pointed at, marked
`with uncommitted changes` when the tree under that directory has moved past it, or `none` outside
git), the warpmap release, the churn window, and a sha256 over the analysed files. that digest is
the list `sha256sum` prints for them, one `<hash>  <path>` line per file sorted by path, hashed
again, so whoever holds the json can check it against their checkout with no warpmap at all:

```
$ jq -r '.scope.inputs.each[].file' audit.json | LC_ALL=C sort | xargs -d '\n' sha256sum --text | sha256sum --text
```

it hashes the bytes on disk, so a checkout with other line endings gives another digest. the
scope also says whether a network call was made (`report` makes none; `explain` is the one command
that can) and gives a coverage word: `complete` when every check ran on every source file found,
`partial` when a check could not run or some files are in a language the graph does not parse,
`unavailable` when nothing could be parsed. the checks that could not run are named by id
(`coupling` and `held-by-one` need git history), as `unsupported_rule_ids` in the json.

the limitations are counts from the run itself: the files parsed, by extension; source files found
in other languages, which get no imports, findings or hotspots; how many import specifiers resolved
to a file in the project and how many did not, and how many of those were relative to the importing
file (a package import is expected to leave the project; a relative one that resolves to nothing is
a stylesheet, an asset, or an import warpmap missed); and how many edges name only types. warpmap
reads source text and never builds, installs or runs the project, and the report says so.

what warpmap measures about how the code is kept - god modules, import cycles, dead code, the
untested share and the type-only edge share - sits in its own maturity section, after the
findings and apart from them. it is measurements, not a rating: each row is a count (out of how
many, for the two shares), how it was measured, and the files behind it, and there is no score
and no severity. a row that found nothing reads `none`, so a check that ran is never a missing
line:

```
### untested: 70 of 99 source files (71%)

Measured as source files no test imports (an import edge from a test, not a line that ran); 3 files that tests import only for their types not counted.

- `wm-untested-b5cb4d3c` 70 files: dev/App.tsx, dev/main.tsx, ...
```

god modules are files whose imports in plus imports out reach 20, re-export barrels left out; a
cycle is every file that reaches the others through imports, reported once however many loops run
through it, type-only imports left out; when it is a single loop its files are in the order they
import each other, otherwise in path order. dead code is the files nothing imports, entry points,
tool configs and test files left out. untested reads the coverage report `testgap` reads when there is
one (a file none of whose lines ran) and the import edge otherwise, and says which. the type-only
edges are the imports that name only types, listed by the files that hold them. in the json it is
`maturity`, one entry per row with `kind`, `count`, `of` (the shares only), `measured` and `items`,
each item an `id`, a `detail` and `files`. the `detail` names the files too and stops after ten
with `and <n> more`; `files` always holds the whole list.

each item's `id` is `wm-<kind>-<hash>`, the hash taken over the kind and the project-relative files
behind it, so a later run on the same code, on any machine, gives the same id and a fix can be
tracked against it. a god module's id follows its file and a cycle's follows its set of files; dead
code, untested and type-only edges are one item per project, so their ids stay put as their files
change.

the findings are what other tools found, one shape whichever tool produced them: `source_tool`,
`rule_id` (the tool's own name for the check), `severity`, `message`, `locations` (each a `file`
and, when the finding points inside it, a 1-based `line`) and `raw`, the record as the tool wrote
it; `kind`, `detail` and `files` stay alongside. warpmap never gives an ingested finding an id of
its own: it is known by its tool and rule. in the markdown each has the tool and rule in its label
and its places as `file:line`. a tool whose output is there but cannot be read is named under the
limitations (`unread_sources` in the json) and makes the coverage `partial`; the rest of the report
still runs.

the first such source is the coverage report: when the project holds one where `testgap` looks for
one, the report adds one `never-ran` finding naming the files with lines to run of which none ran
under the suite, its tool named for the report's format (`lcov`, `istanbul` or `cobertura`).

the second is SARIF 2.1.0, which most scanners and linters can write (gitleaks, semgrep, ruff,
ESLint through a formatter, Trivy and more). warpmap runs none of them: run the tool yourself and
hand its log to `report` with `--sarif`, once per file:

```
$ gitleaks detect --redact --report-format sarif --report-path leaks.sarif
$ warpmap report . --sarif leaks.sarif --sarif semgrep.sarif -o audit.md
```

each run in a log is a source named by its `tool.driver.name`; each result becomes a finding
with the result's `ruleId`, its `message.text`, and a severity from its `level` (or its rule's
default level): `error` is high, `warning` medium, `note` and `none` low, and no level at all
reads as a warning, as SARIF defines it. results whose `kind` is `pass` or `notApplicable` are
left out. each location's `artifactLocation.uri` becomes a project-relative path: a relative
URI is read against the project, a `file://` URI or one under `originalUriBaseIds` is made
relative to it, and a place outside the project is dropped from the finding. `raw` holds the
result as the tool wrote it with every `snippet` taken out, since a secret scanner puts the
matched text there. a `--sarif` file that is not there is a usage error (exit 2); one that is
not SARIF 2.1.0 is named under the limitations as `sarif` and the rest of the report runs.
`collect` does not take `--sarif`.

the third is what dependency tools write, which is not SARIF-shaped: a bill of materials
(CycloneDX or SPDX, JSON) listing the packages the project ships, and a vulnerability report
(Grype or OSV-Scanner, JSON) listing the advisories against them. again warpmap runs none of them;
hand each file to `report` with `--deps`, once per file, and it tells the format from the content:

```
$ syft dir:. -o cyclonedx-json=sbom.cdx.json
$ grype dir:. -o json --file grype.json
$ warpmap report . --deps sbom.cdx.json --deps grype.json -o audit.md
```

each advisory is a finding of the tool that reported it (`grype`, or `osv-scanner`): the rule id
is the advisory id, the message names the package, its version and ecosystem and the advisory's
summary, the places are the manifests or lockfiles it was found through, and `fixed in` follows
when the report names a fixed version. Grype's severity word, or the CVSS score OSV-Scanner gives
a group of aliases (else the advisory database's word), is read as high (critical, high, 7.0 and
up), medium (medium, moderate, 4.0 to 6.9) or low (low, negligible, under 4.0); an advisory with
no rating reads as medium. OSV-Scanner's groups are one advisory each, under the first of their
ids. a lockfile outside the project is left off the finding; a path Grype writes from the root
of the scanned directory (`/package-lock.json`) is read against the project. the components of a
bill are every package it lists, nested ones included, leaving out file entries and the document's
own subject (CycloneDX `metadata.component`, the package an SPDX document `DESCRIBES`).

with `--deps`, the report gains a `## dependencies` section after the findings: the inventory,
every component once (by purl) with a count per ecosystem and a line per bill, then the
vulnerable packages, each with its advisories counted by severity, the fixed versions and the
files, most high advisories first. the same vulnerability from two scanners, an advisory id from
one and its CVE from the other, shares an alias and is counted once, at the higher rating. in the
json it is `dependencies`: `sources` (each `file`, `format`, `tool`, `components`, `advisories`),
`components` (each `name`, `version`, `ecosystem`, `purl`), the inventory in full, which is the
list to keep, and `vulnerable` (each package with `high`, `medium`, `low`, `advisories` with their
`id`, `aliases`, `severity` and `source_tools`, `fixed_in` and `files`). files are named by their
base name only. a `--deps` file that is not there is a usage error (exit 2); one in none of the four
formats, or in their XML or tag-value forms, is named under the limitations as `deps`. without
`--deps` neither the section nor the key is there. dependency trees (`npm ls`, `pipdeptree`) are
not read.

each hotspot carries its `file`, `score`, `churn` and `complexity`, down the same top ten the
markdown table prints. files are named relative to the project you pointed at, exactly as
every other command names them, so the document and the json agree file for file and neither
carries a path off the machine that ran the audit. `findings`, `maturity` and `hotspots` are
always lists, empty ones included, so nothing has to special-case a project with nothing to report.

the report opens with its lead signals, above the findings. first, the files that keep changing
together with no import between them ([below](#files-that-change-together)), up to ten pairs. in
the json they are `coupling`, a list like the other two, each pair with `a`, `b`, `together`,
`changes_a`, `changes_b` and `score`.

second, the hotspots one person holds: of the top ten, the files whose leading author made more
than half of the file's commits, with that person's share
(`` `src/form.ts` - Ada made 7 of its 9 commits (78%) ``). the share counts the file's whole
history, the way `ownership` counts authors. when every commit in the churn window (`--months`)
comes from one person, the section says so in one line instead,
`one author across the window: every file has a bus factor of 1`. in the json, `window_authors`
is the number of people in the window and `held_by_one` lists the same rows, each with `file`,
`author`, `commits`, `total` and `share` (0 to 1); it is empty when the window holds one author.

third, with `--sarif` only, the scanner findings that point into one of the top ten hotspots,
hottest file first: a secret or a lint error in a file that changes often and is complex is the
one to read before the rest
(`` `src/form.ts:12` - hotspot #2 (score 0.812) - **[high] semgrep js.no-eval** - ... ``). a
hotspot with no churn in the window is not joined, and a finding with places in two hot files is
listed at each. in the json it is `findings_in_hotspots`, each with `file`, `line`, `hotspot`
(the rank), `score`, `source_tool`, `rule_id`, `severity` and `message`; without `--sarif`
neither the section nor the key is there.

fourth and fifth, the two lists `coverage --hot` and `--wide` print: of the top ten hotspots with
churn in the window, the files with lines no test ran, hottest first, and the files the most
shipped files depend on with lines no test ran, up to ten, each item under its own id
(`wm-hot-uncovered-<hash>`, `wm-wide-uncovered-<hash>`, the hash over the file) with its sort key
and its lines beside each other, not combined:

```
- `wm-hot-uncovered-1722ef5a` `src/b.ts` - hotspot #2 (score 0.333, churn 2) - 75.0% of 4 lines ran, never ran: 2
- `wm-wide-uncovered-c3f5c168` `src/dep.ts` - 2 shipped files depend on it - 50.0% of 2 lines ran, never ran: 1
```

the hot list walks the report's own hotspots table. with no coverage report read, both lists say so
and fall back to the files no test imports, the structural measure `testgap` uses, under the ids
`wm-hot-untested-<hash>` and `wm-wide-untested-<hash>`; one list never mixes the two. in the json
it is `exposure`: `tested_by` (the report's path, or `imports`), `hot` (each with `id`, `file`,
`hotspot`, `score`, `churn`, and `lines` and `uncovered` when a report was read) and `wide` (`id`,
`file`, `shipped`, and the same two).

`warpmap report . --format sarif` prints warpmap's own findings as SARIF 2.1.0 instead, for GitHub
code scanning or any other SARIF viewer (`--format markdown` and `--format json` are the other two,
`--json` the same as the second; `-o` writes a file). it is one run, its tool `warpmap` at the
release that ran and its `automationDetails.id` `warpmap/`, and it holds the maturity items that
point at files: god modules, import cycles, dead code and the untested files, one result per item.
each result's `ruleId` is the item's kind (`god-module`, `cycle`, `dead-code`, `untested`), its
`wm-` id is the `warpmapId/v1` entry of `partialFingerprints`, its locations are the item's files,
relative to the project, and its `level` is `note`, since the maturity rows measure and do not rate.
the type-only edge share is a measurement of the graph, not a place to fix, and is left out. what
other tools found never goes in: a file `--sarif` read stays that tool's own, so upload it beside
warpmap's rather than through it (code scanning rejects one file holding two runs of a tool and
category). paths are relative to the directory you pointed at, so run it on the repository root for
code scanning to place them:

```
$ warpmap report . --format sarif -o warpmap.sarif
```

```yaml
      - uses: github/codeql-action/upload-sarif@v4
        with:
          sarif_file: warpmap.sarif
```

the job needs `security-events: write`.

### then keep it from getting worse

snapshot the state you inherited, change something, and ask whether it got better or worse:

```
$ warpmap baseline .
baseline saved: 8 files, 7 edges, 0 cycles, 0 god-modules

$ warpmap diff .
since baseline: edges +0, cycles +0, orphans +0, god-modules +0, net complexity +18
1 files got more complex:
  +18  src/store/session.ts
verdict: WARN - the code grew more complex on balance; read the list above
```

the verdict has two tiers. a structural regression is `RISK UP`: more import cycles, more god
modules, or more dead code (`orphans`, files nothing imports; entry points such as `index`,
`main`, `app`, `.d.ts`, test files and test directories, `*.config.ts`-style tool configs and
Python `__init__.py` / `__main__.py` never count). dead code is judged on the net count, so
deleting one dead file balances adding another.

complexity growing is a `WARN`. a feature adds code, and a gate that fails every pull request
that adds an `if` gets switched off: replayed over thirty merged pull requests each of
react-hook-form and of hono, up to mid-November 2026, a complexity term that failed the build
stopped 44 of the 60, every one of them on that term alone. so the term is weighed by magnitude - `net complexity` is what the
shipped files gained, less what they lost and the scores of removed files - and a positive net
warns. `--fail-on warn` makes a warning exit 1 as well, for a project that wants it strict.

a module that starts importing another it did not import at the baseline is also a `WARN`. a
module is a directory, and `diff` lists each new pair with the first import behind it, ranked by
how many shipped files (tests left out) depend on the target, so a new path into something half
the code relies on comes first:

```
$ warpmap diff .
since baseline: edges +0, cycles +0, orphans +0, god-modules +0, net complexity +0
1 new dependency between modules (a module is a directory), most depended-on target first:
  src/ui -> src/db  1 import src/ui/form.ts -> src/db/conn.ts; src/db has 3 shipped dependents
verdict: WARN - a module started importing one it did not import before; read the list above
```

a pair whose imports all name only types is listed, marked `types only`, and does not warn,
since the compiler erases those imports. neither does a pair with a directory that did not exist
at the baseline: wiring in a new module is how a feature lands. imports made from or into test
files are left out. it is a warning and not `RISK UP` because a directory is a rough stand-in for
a module, and a pull request that passed before should not start failing on it. a snapshot saved
by an older version holds no import list: `diff` says so on stderr and lists nothing until
`baseline --force` replaces it.

test files (the ones `testgap` treats as tests) are left out of the complexity count both ways, so
adding or growing tests cannot move the verdict. `diff` prints them on a line of their own,
`3 test files grew (not part of the verdict)`, and a snapshot saved by an earlier version needs no
re-baseline for this.

a file that is new since the baseline counts as more complex by its whole score, and a removed
one takes its score off the net. a file moved or renamed without changing its score is neither: a removed file and a new one
with the same score pair off as one file that moved. a file that moved and grew counts as new.

`diff` exits non-zero on a structural regression, which is what makes it usable as a CI gate. the
exit code says which outcome it was:

- `0` - no net degradation, or a `WARN` (the verdict line tells the two apart)
- `1` - `RISK UP`, the change made things worse; with `--fail-on warn`, a `WARN` too
- `2` - no comparison was made: there is no baseline, the baseline cannot be read, the
  command was called wrong, or `warpmap.json` is malformed. the reason goes to stderr, so a gate that never had a baseline does
  not read as a change that made things worse

with `lizard` on `PATH` the snapshot also keeps every function's length, arguments and cyclomatic
complexity, and `diff` lists the functions that are new or grew in any of the three, before and
after (`grown  src/a.ts parse - arguments 2 -> 9, lines 30 -> 140, CCN 4 -> 22`), most complex
first. the list is printed only; it does not change the verdict or the exit code. without lizard,
or against a snapshot saved without it, `diff` says on stderr that per-function data is
unavailable and lists nothing.

the snapshot is a single file, `.warpmap/baseline.json`. `baseline` will not replace one that already
exists, because re-baselining a worse tree makes every later `diff` pass; it exits 2 and says when
the snapshot was saved. `baseline --force .` replaces it on purpose. after upgrading warpmap, run
`baseline --force .` once: cycles leave type-only imports out now, so a snapshot saved by an older
version counts more of them, and until it is replaced a new cycle can hide behind that drop.

the same loop run end to end against a real 95-file project, with the numbers it returned and
what they did and did not mean, is in [examples/worked-audit.md](examples/worked-audit.md).
the four questions to answer before splitting the file everyone edits - is it the one, how far a
cut reaches, what catches a mistake, what moves with it - run against a public library, are in
[examples/untangling-a-legacy-module.md](examples/untangling-a-legacy-module.md).
what `trace` and `risk` said before two merged refactors, checked against what each one changed,
a hit and a miss, is in [examples/blast-radius-before-a-refactor.md](examples/blast-radius-before-a-refactor.md).

## what it does

**understand**
- `analyze <dir>` - the dependency graph (`--json`, `--dot` for graphviz). an import that names
  only types (`import type`, `export type ... from`, or a braced list where every name is marked
  `type`) stays in the graph, marked `"TypeOnly": true` in the json and drawn dashed in the dot;
  a list that mixes types and values is a value import
- `hotspots <dir>` - the files that change often AND are complex; start here. `--json` prints
  `{"measure": "cx" or "ccn", "hotspots": [...]}`, each row the `file`, `score`, `churn`,
  `complexity` and `loc` (non-blank lines that are not comments, whichever measure ranked).
  in a workspace monorepo one busy package sets the scale for every file, so a quieter package's
  hottest file can score near 0 and fall below the cut; `--by-package` ranks each package on its
  own scale, `-n` rows each, packages in the order of their hottest file and files in no package
  last. a package is a directory a root `package.json` `workspaces` glob or `pnpm-workspace.yaml`
  names that holds its own `package.json`; Python workspaces are not read. with `--json` it prints
  `{"measure": ..., "packages": [...]}`, each with its `package` (`""` for files in none), `files`,
  `churn` and `hotspots`. a project that is not a workspace prints the plain ranking
- `trace <dir> <file>` - blast radius: everything that depends on a file, shipped files first and
  tests after, with both counts; exits 2 when the file is not in the graph
- `dead` / `cycles` - orphans, import cycles (one row per set of files that import each other,
  largest first). the compiler erases a type-only import, so it closes no cycle; the report and
  `baseline` / `diff` count cycles the same way. under `verbatimModuleSyntax` a braced list of
  types alone still loads its module, which this does not see
- `god <dir>` - over-central modules: files whose fan-in + fan-out is 20 or more, the same line
  the report's god-module maturity row and the `baseline` / `diff` count use. a file that only
  re-exports (`export ... from`, `export * from`) is a barrel, not a god module: it is left out
  and one line says how many; `--all` ranks every file with an import edge, barrels included
- `ownership <dir>` - knowledge risk: hotspots only one person has ever touched. when every
  commit in the window comes from one person it prints that one line instead of a row per file.
  `--json` prints `{"window_authors": <count>, "hotspots": [...]}`, each row the `file` and its
  count of `authors`, every row kept whatever the window holds
- `coupling <dir>` - files that keep changing in the same commits with no import between them
  (`-n`, `--json`, `--months` or `--commits`)
- `dashboard <dir>` - the hotspot ranking as a treemap on one html page
- `collect <dir> -o <folder>` - the analysis in one folder, with no line of your source in it,
  for you to read before you send it to anyone

**guard changes** (the ratchet)
- `baseline <dir>` - snapshot the current state; exits 2 if a snapshot exists, `--force` replaces it
- `diff <dir>` - did the change make the codebase better or worse? lists the modules that started importing each other; exits 1 on a structural regression (and on a warning with `--fail-on warn`), 2 when there is no baseline to compare against
- `risk <dir> <file>...` - blast radius + test gaps for the files you are about to change; exits 2 when a file is not in the graph, so a mistyped path cannot pass the check; `--skip-missing` assesses the files it does hold and names the rest on stderr, which is what the Action uses
- `tests <dir> <file>...` - the test files a change can break, one per line to hand to the
  runner; `-` reads the list from stdin, `--base <ref>` from git; exits 3 when the change holds a
  file the graph cannot place (see below)
- `testgap <dir>` - untested files, ranked by how much depends on them, ties broken on direct
  shipped importers. `--json` prints `{"tested_by": ..., "untested": <count>, "types_only": <count>, "files": [...]}`,
  each row the `file`, its `blast` and `direct`, and `"types_only": true` on a file tests import
  only for its types. with a coverage report present, tested means its lines ran (see above)
- `coverage <dir>` - what the project's coverage report says ran: lines and functions in total,
  then per file the covered share and the lines that never ran as ranges (`--from`, `-n`,
  `--json`; see above); `--hot` and `--wide` list the hotspots and the widest-reach files with
  lines that never ran instead; `--run` runs the project's coverage command first (`--timeout`)

**work with agents**
- `brief <dir> <file>` - a context pack to hand an agent before it touches a file
- `explain <dir>` - deprecated, removed in 0.3.0; `brief` and `mcp` give an agent the same
  facts to narrate
- `mcp` - run as an MCP server so an agent can query the risk map live
- `hazards <dir>` - where an agent edit is most likely to do damage, the guardrails and
  instruction files the repo has, and a floor on the commits that name an agent (`--json`; see
  below)
- `agents <dir>` - the top hotspots, their shipped dependents and whether a test runs them, as a
  short block for `AGENTS.md` (`-o FILE` writes it; see below)
- `badge <dir>` - the share of source files no test runs, as a shields.io endpoint json (`-o FILE`;
  see below)

json from `hotspots`, `ownership` and `testgap` names files the way their text does, relative to
the analysed directory with forward slashes; `-n` caps the list, and a project with nothing to
rank prints an empty list rather than `null`. the stderr notes stay on stderr, so stdout parses.

multi-language: the import graph, and every command built on it, reads TypeScript / JavaScript /
Python today. `hotspots` and `ownership` also rank Go, C#, Java, Ruby, Rust, PHP, Swift, Kotlin,
Scala and C/C++. a Python import, relative or absolute, resolves to the project's own files; an
absolute one is looked up under the parent of each top-level package, the deepest directory
holding every analysed file and its `src/`, and a script's own directory. a name with no file
under those, like an installed package or the standard library, adds no edge.

authors: `ownership` and `brief` count people, not name strings. git applies the repo's
`.mailmap` first, then commits that share an email, or a name up to case, count as one person,
shown under the name they used most. someone who committed under a different name AND a different
email, with no `.mailmap` line joining the two, still counts twice; add the line to fix the count.

## the tests a change can break

on a large suite, running every test on every change is slow, and picking folders by hand both
misses tests and runs ones the change cannot reach. `tests` names the test files that reach the
changed files, one per line, so the list can go straight to the runner:

```
$ warpmap tests . src/store/session.ts
tests/session.test.ts
tests/widget.test.tsx
2 of 3 test files selected
```

a test is selected when it is part of the change, or when it imports a changed file directly or
through others, at any depth (the blast radius `trace` lists, tests only). an `import type` counts:
a type change breaks a type check. stdout holds the paths, relative to the directory, in path
order, and the count goes to stderr. `--why` adds the changed files each test reaches, which is for
reading rather than for the runner:

```
$ warpmap tests . --base main --uncommitted --why
tests/client.test.ts  via src/api/client.ts
tests/session.test.ts  via src/store/session.ts
tests/widget.test.tsx  via src/store/session.ts
3 of 3 test files selected
```

the changed files come from the command line, from stdin one per line with `-`, or from git:
`--base <ref>` reads `git diff --name-only <ref>...HEAD`, what the branch changed since it left
`<ref>`, and `--uncommitted` adds the files changed since the last commit, staged or not, and the
untracked files git does not ignore (alone, it reads only those). only changes under the directory
are read, and only tests under it are selected, so point it at the root that holds both. a file
whose timestamp moved with no change to its content can still read as changed; that only selects
more.

some changes the graph cannot answer for. a changed file it does not hold (`package.json`, a
lockfile, `tsconfig.json`, `warpmap.json`, a `.json` or `.snap` a test reads, any file outside
`.ts`, `.tsx`, `.js`, `.jsx` and `.py`, a file in a directory the walk skips), a `<tool>.config.<ext>` such as `vitest.config.ts`, and a
deleted source file all make the selection untrustworthy. the graph is built from the files on
disk, so it no longer knows what imported a deleted one, and warpmap does not rebuild the old
graph from the base ref. then it prints `run the full suite: <file> ...` on stderr for each such
file, prints nothing on stdout, and exits 3. `--ignore <pattern>` (repeatable) excuses the
files it matches, read the way `warpmap.json` reads `ignore`, against the path and against the file
name, so `--ignore '*.md'` lets a docs change through. a deleted test file has nothing left to run
and is only named on stderr. a changed `conftest.py` selects every test under its directory, since
pytest loads it by place, not by import; it is never listed itself.

exit codes: `0` with a selection (an empty one included), `2` when the command was called wrong
or git could not read the ref, `3` for run the full suite.

what the graph cannot see, and so `tests` cannot either: a dynamic import with a computed path, a
path built from strings, a source file a test reads at run time instead of importing it, and a
global setup file a runner config names. none of it shows up as an import, so a change there
selects too little and says nothing. a coverage report does not help here: a merged report says which lines the suite ran, not
which test ran them, so the selection stays on the graph even when `testgap` reads one. keep the
full suite running on the main branch; the selection is for the loop before that.

## files that change together

two files that keep changing in the same commits depend on each other somehow. when neither
imports the other, the import graph cannot show it: a shared object passed around as a value, a
format both sides read, a rule written down twice. `coupling` finds those pairs from history. on
a repo where `src/a.ts` and `src/b.ts` changed together in three commits, and `src/c.ts` and the
`src/d.ts` it imports changed together in three others:

```
$ warpmap coupling .
coupling: 6 commits in the last 6 months, 0 of them not counted for changing more than 20 files
files that change together, 3 or more shared commits at a score of 0.30 or more (pairs an import joins left out):
  1.00  together=3/3   src/a.ts + src/b.ts
```

`together=3/3` is three shared commits out of the three that changed the quieter of the two files,
and the score is that share. a pair is listed when it shares at least 3 commits at a score of
0.30 or more; a commit that changed more than 20 files is not counted at all, neither for its
pairs nor for its files' change counts, since a bulk rename or a formatting pass changes
everything together and says nothing about which files depend on each other. a repo that squashes
large pull requests into one commit loses its coupling inside them the same way; the first stderr
line says how many commits were left out. those three thresholds are the ones
[codebase-memory-mcp](https://github.com/DeusData/codebase-memory-mcp) (MIT) uses in
`src/pipeline/pass_githistory.c`; it reads a year of history, warpmap reads the `--months` window,
6 by default, like every other command. merges are not counted, a renamed file counts under its
new name, and test files are left out, since a test changes with the code it covers by design.

a pair joined by an import, either way, is left out, but imports are only read in ts, tsx, js,
jsx and py files. `coupling` lists every language `hotspots` ranks, so in a Go or C# project a
listed pair may well import one another; a second stderr line says so whenever such a file was
walked. pairs come highest score first, then most shared commits, then by path; `-n` caps the
list (15 by default) and `--json` prints it as `{"pairs": [...]}` in the report's `coupling`
shape.

## the dashboard

a ranked list tells you the order. it does not tell you how much of the codebase the top of
that list actually is. `warpmap dashboard` answers that: the ranking as a treemap, one box per
source file, nested by directory. it ranks the TypeScript, JavaScript and Python files with the
internal measure, so on a project with other languages, or with lizard on your `PATH`, it is
not the list `hotspots` prints.

```
$ warpmap dashboard . > dashboard.html
```

a box's area is the file's complexity score and its colour is the hotspot score, so the large
red block is the file that is both hard to read and changing constantly, and the pale slivers
are the ones you can leave alone. hover a box for its path and the three numbers behind it;
the table under the map repeats the top ten, so the numbers are readable without a pointer.
a file with no code in it still gets a one-unit sliver rather than vanishing off the map.

the colour ramp runs on the square root of the score rather than the score itself. the score
is normalised churn times normalised complexity, which is heavily skewed: on a real repo
almost every file sits below 0.05, so a linear ramp paints one box red and everything else
white. the square root spreads that crowded low end without reordering anything.

### reading the map

- **colour never outruns size.** the score is churn share times complexity share, so no file
  scores more than its complexity over the largest file's. a small box is never dark; a dark box
  is always one of the larger ones.
- **a large pale box is complex code that is quiet.** a box whose hover reads score `0.000` changed
  in no commit inside the churn window (`--months`, 6 by default). they are where
  a change is expensive but not where changes keep happening.
- **the colours are relative.** the darkest box is the top of the ranking, but it is full red only
  when the most-changed file is also the most complex one; otherwise the top score sits below
  `1.000` and the whole map reads paler. scale is set by this project in this window, so two
  maps, of two projects or of one project a month apart, do not compare colour for colour.
  compare the ranks in the table instead.
- **no churn at all, no colour signal.** with no git, or no commit in the window that touched a
  ranked file, every score is the complexity share alone, so the colour repeats the size. the
  churn line on stderr says when that happened.
- **a directory's area is the sum of its files.** a big frame is a lot of code, not a lot of risk;
  the risk is in the colour of what it holds. a frame too small to keep a header strip hands all
  its space to its files and shows no name.
- **tests are not on the map.** the header reads `<files> files, <edges> import edges, <n> ranked`:
  the first count is every source file in the graph, the last is the ones on the map, and the
  difference is the test files, left out for the same reason `hotspots` leaves them out.
- **hover is the only interaction.** a file's name is cut short with `..` to fit its box, and left
  off a box too small to hold it; hovering any box, file or directory, shows its full path as the
  browser's own tooltip. nothing on the page is a link or responds to a click.

the page is one file, and there is nothing in it but markup, css and inline svg. the layout
is computed before the file is written, so there is no javascript, no web font and no request
of any kind: it renders identically on a machine with no network, and it can be mailed or
committed next to the code it describes. the same project renders the same bytes twice, so
two of them diff.

`warpmap dashboard . -o dashboard.html` writes the page to a file instead of stdout, the same
way `report` does.

## the evidence in one folder

when someone else is going to read the numbers, run the analysis on your own machine and hand
over the result, not the code:

```
$ warpmap collect . -o evidence
```

`collect` writes one folder and stops. it sends nothing anywhere; reading the folder and sending
it on is yours to do. it writes only into a new or empty folder, and a missing tool never stops
it. this is everything that can be in it:

- `report.json` - what `warpmap report --json` prints.
- `analyze.json` - what `warpmap analyze --json` prints: every file in the import graph and
  every edge between two of them.
- `tools.txt` - `warpmap <version>` first, then a line each for gitleaks, lizard and jscpd: the
  first line its own version command printed, `absent` when it is not on your `PATH`, and
  `, run failed` after the version when it was found but did not finish. the reason goes to
  stderr, not into the folder.
- `gitleaks.json`, when [gitleaks](https://github.com/gitleaks/gitleaks) is on your `PATH`:
  `gitleaks detect --redact` over the directory - its git history inside a repo, the files on
  disk outside one. each finding keeps the rule and its description, the file, the line and
  column span, the commit and its date, the entropy, the tags and the fingerprint. the rest is
  left out: `--redact` masks the secret but keeps the text around it in `Match`, and a finding
  also carries the commit's author, email and message.
- `lizard.csv`, when lizard is on your `PATH`: a row per function with its lines of code,
  cyclomatic complexity, tokens, parameter count, length, file, name, and first and last line.
  lizard's full signature column is left out, because it spells out parameter names and default
  values; the bare function name stays.
- `jscpd.json`, when [jscpd](https://github.com/kucherenko/jscpd) is on your `PATH`: each
  duplicated block as its format and kind, its line and token counts, and the two files with the
  lines it spans in each, plus the totals. jscpd's own report carries the duplicated code itself
  (`fragment`) and, with blame on, who wrote it; both are left out.

the optional tools' output is filtered by what to keep, not by what to drop: named fields for
gitleaks and lizard, and for jscpd the named text fields plus any number. so a text field a
later version adds stays out of the folder until warpmap is changed to keep it.

what the folder does name: paths relative to the project, the function names lizard reports,
commit hashes and gitleaks' rule names. what it does not hold is a line of your source. a test
holds that line: it seeds one string into every line of a small project, in a comment, a string
literal and a default argument, runs `collect` with stand-ins for the three tools that echo the
string in every field where the real tools put source text or a person's name, and fails if it
turns up in any file of the folder:

```
$ go test -run TestCollect .
```

to check a folder yourself, every file in it is plain text. take a line you know is in the code,
a comment or an unusual string, and search for it:

```
$ grep -r "a line from your code" evidence/
```

nothing should come back, short of a line that is only a path or a function name.

## configuration (optional)

drop a `warpmap.json` in the directory you analyse. every project works without one, and a
project that has none behaves exactly as it did before the file was supported.

```json
{
  "ignore": ["vendor", "src/generated"],
  "thresholds": { "blast": 10 }
}
```

`ignore` adds to the directories always skipped (`node_modules`, `.git`, `dist`, `build`,
`.venv`, `venv`, `__pycache__`, `.tox`, `.next`, `.nx`, `.turbo`); it
does not replace them, so listing your own does not bring `.git` back. a pattern with no slash
matches a directory of that name at any depth, the way the built-ins do; a pattern with a slash
is anchored where you wrote it, so `src/generated` skips that one and leaves `lib/generated`
alone.

both lists apply on top of git's. inside a repo, the files read are the ones `git ls-files`
lists: tracked, plus untracked ones `.gitignore` does not drop, so a virtual environment or a
cache under any name stays out without being listed here. git lists a nested repo or a
submodule as one entry, so each is asked for its own files under its own `.gitignore`; one the
outer repo ignores stays out with everything else it ignores. a folder
no repo covers - a code drop with no history, or a folder of checkouts - is walked on disk, and
any repo found in it is listed by its own git; so is a folder its outer repo ignores, which is
how a folder of clones kept out of a parent repo still gets read. without `git` on `PATH`,
everything is walked.

`thresholds.blast` is where `risk` starts calling a change risky: a file with more than this
many dependents, and no test, is what it reports and exits non-zero on. the default is 10.

`coverage.command` is the line that writes your coverage report, `{"coverage": {"command": "make
coverage"}}`. it only chooses what `coverage --run` runs, through the shell, in place of the
command warpmap would look for (see the coverage section above); on its own it runs nothing, and
no other command reads it.

a malformed `warpmap.json` stops the command rather than being worked around. the numbers decide
what the tool reports, so guessing them is worse than saying so.

## on a pull request

the ratchet earns its keep in CI, so warpmap ships as a github action. it snapshots the commit
your pull request targets, compares the branch against that snapshot, and writes the result to
the pull request.

```yaml
name: warpmap
on: pull_request

permissions:
  contents: read
  pull-requests: write

jobs:
  ratchet:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v5
        with:
          go-version: "1.24"
      - uses: dfedoryshchev/warpmap@main
```

`fetch-depth: 0` is not optional. the action exports the base commit of the pull request to take
the baseline from, and a shallow checkout does not contain it; without it the action stops and
says which commit it could not find. it builds warpmap from its own source rather than
downloading a release, so the runner needs a go toolchain, which is what `setup-go` is for. pin
`@main` to a commit if you want it to stop moving under you.

the comment carries two blocks. the first is `diff` against that baseline. the second is `risk`
over the source files the pull request adds or changes, which is where `thresholds.blast` decides
what counts as risky:

~~~
### warpmap: high-blast untested files changed

the ratchet, against `de4ccf0`:

```text
since baseline: edges +0, cycles +0, orphans +0, god-modules +0, net complexity +50
1 files got more complex:
  +50  src/core.ts
verdict: WARN - the code grew more complex on balance; read the list above
```

the 1 source file(s) this pull request adds or changes:

```text
  src/core.ts: blast=4, shipped=4, UNTESTED
combined blast radius: 4 files, 4 shipped
verdict: 1 changed file(s) are high-blast AND untested - add tests before changing
```
~~~

pushing again edits that comment rather than adding another one.

| input | default | what it does |
|---|---|---|
| `directory` | `.` | the directory to analyse, relative to the repository root |
| `base-sha` | the pull request's base commit | what the baseline is taken from |
| `fail-on-risk` | `true` | `false` still reports, and leaves the job green |
| `fail-on` | `risk` | `warn` fails the job on a warning as well: net complexity growth, or a new dependency between modules |
| `comment` | `true` | `false` gates without writing to the pull request |
| `token` | `github.token` | needs permission to write pull request comments |
| `pr-number` | the pull request's number | which pull request to comment on |

outputs: `ratchet` (`ok`, `warn` or `risk-up`), `risk` (`manageable`, `risky`, or `skipped` when the pull
request changes no source file), `report` (the comment body) and `comment-url`.

two things worth knowing. the action analyses exported copies of the two commits, so it writes
nothing into your checkout - no stray `.warpmap/` afterwards. and commenting is best-effort: with
no token, without `curl` and `jq` on the runner, or against an api that refuses the write, it logs
why, leaves the report in the job log and the job summary, and gates exactly as it would have. a
build that was going to pass does not fail because a comment did not land.

## driving it from an agent

`warpmap mcp` puts the audit behind an MCP server, so an agent can ask what a file drags with it
rather than guess. it is stdio only: one JSON-RPC request per line on stdin, one reply per line
on stdout, no port and no daemon. it answers each line as it arrives and exits 0 when stdin
closes, so a client can hold one process open for a whole run or start one per question.

start it in the directory you want analysed. the session below is the whole surface, against the
same sample project as the audit above:

```
$ warpmap mcp
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","clientInfo":{"name":"demo","version":"0.0.0"}}}
{"id":1,"jsonrpc":"2.0","result":{"capabilities":{"tools":{}},"protocolVersion":"2024-11-05","serverInfo":{"name":"warpmap","version":"0.2.0-dev"}}}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"id":2,"jsonrpc":"2.0","result":{"tools":[{"description":"rank the riskiest files (churn x complexity)","inputSchema":{"properties":{"dir":{"type":"string"}},"required":["dir"],"type":"object"},"name":"hotspots"},{"description":"blast radius: files that depend on a given file","inputSchema":{"properties":{"dir":{"type":"string"},"file":{"type":"string"}},"required":["dir","file"],"type":"object"},"name":"trace"},{"description":"blast radius + test gaps for the files a change touches, with a verdict","inputSchema":{"properties":{"dir":{"type":"string"},"files":{"items":{"type":"string"},"type":"array"}},"required":["dir","files"],"type":"object"},"name":"risk"},{"description":"untested files ranked by blast radius","inputSchema":{"properties":{"dir":{"type":"string"}},"required":["dir"],"type":"object"},"name":"testgap"},{"description":"the test files a change can break: tests (run only these), or fullSuite true with the reason","inputSchema":{"properties":{"base":{"type":"string"},"dir":{"type":"string"},"files":{"items":{"type":"string"},"type":"array"},"ignore":{"items":{"type":"string"},"type":"array"},"uncommitted":{"type":"boolean"}},"required":["dir"],"type":"object"},"name":"tests"}]}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"hotspots","arguments":{"dir":"."}}}
{"id":3,"jsonrpc":"2.0","result":{"content":[{"text":"src/store/session.ts  1.000\nsrc/api/client.ts  0.360\nsrc/ui/Widget.tsx  0.096\nsrc/util/format.ts  0.072\nsrc/util/uuid.ts  0.024\nsrc/api/index.ts  0.008\nsrc/store/index.ts  0.008\n","type":"text"}]}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"trace","arguments":{"dir":".","file":"src/store/session.ts"}}}
{"id":4,"jsonrpc":"2.0","result":{"content":[{"text":"3 files depend on src/store/session.ts (2 shipped, 1 test)\nsrc/store/index.ts\nsrc/ui/Widget.tsx\ntests:\ntests/session.test.ts\n","type":"text"}]}}
{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"risk","arguments":{"dir":".","files":["src/store/session.ts"]}}}
{"id":5,"jsonrpc":"2.0","result":{"content":[{"text":"  src/store/session.ts: blast=3, shipped=2, tested\ncombined blast radius: 3 files, 2 shipped\nverdict: manageable\n","type":"text"}]}}
```

the handshake advertises `tools` and nothing else: there are no resources and no prompts. the
server answers three methods, `initialize`, `tools/list` and `tools/call`. anything else,
including a line that is not valid JSON, is skipped with no reply at all, so a client must not
block waiting for one. a `tools/call` naming a tool it does not have is answered, but as
ordinary text (`unknown tool: hotspot`) rather than a JSON-RPC error.

every tool returns a single text block; `tests` adds a structured result beside it, described
below. `hotspots` is the ranking, up to ten lines, without the
churn and complexity columns; it ranks the TypeScript, JavaScript and Python files with the
internal measure, so it is the order `warpmap hotspots` prints when the project has no other
languages and lizard is not on the `PATH`. each line is the path
first, then two spaces, then the score, so a client can take the first field as the file and the
last as the number:

```
src/store/session.ts  1.000
src/api/client.ts  0.360
src/ui/Widget.tsx  0.096
src/util/format.ts  0.072
src/util/uuid.ts  0.024
src/api/index.ts  0.008
src/store/index.ts  0.008
```

`trace` opens with the count and its shipped and test halves, then names every shipped dependent
on a line of its own, relative to `dir` and in alphabetical order, then a `tests:` line and the
tests in the same order, so the list is the same from one call to the next. `testgap`
is the files no test imports, widest blast radius first, up to ten lines, each the path, two
spaces, then how many files depend on it; a file tests import only for its types is left out of
the tool's list, since it has no tag there. `risk` takes the files a change is about to touch as
`files`, a list of paths relative to `dir`, and answers with exactly the text `warpmap risk`
prints: a line per file with its blast radius, how many of those are shipped files, and whether
a test runs it (`tested`, `UNTESTED`, or `types only, checked by the compiler`), the combined blast radius with its shipped count, then the verdict, judged against `thresholds.blast` from the project's `warpmap.json`.
where the command exits 1 on a risky change, the tool says so only in the verdict line. a path
the graph does not hold comes back as an error result naming it, from `trace` and `risk` alike.
`warpmap brief <dir> <file>` still packs the hotspot rank and the ownership count alongside the
blast radius, so an agent that can also run a command gets more than the tools carry.

four things worth knowing before wiring it up:

- `dir` is resolved against the working directory the server was started in. an absolute path
  works too.
- the paths `hotspots`, `trace` and `testgap` return are relative to `dir`, with forward
  slashes on every platform, however `dir` was spelled. that is exactly what `trace` wants as
  its `file` and `risk` wants in its `files` with the same `dir`, so the tools compose.
- `warpmap.json` is read from the analysed directory, so a project's `ignore` globs apply to
  what the server reports. a malformed one fails that call alone: the reply carries the parse
  error as its text with `isError` set, and the server goes on answering.
- churn comes from `git log` over the last 6 months, so a directory with no history in that
  window is ranked by complexity alone, the same caveat as the first audit above. the line
  counting the window's commits goes to the server's stderr, never into the tool's text.

`tests` is the selection from [the tests a change can break](#the-tests-a-change-can-break) as a
tool, so a harness can run only the tests a change reaches between steps and the full suite before
it hands back. it takes `dir` and either `files` (paths relative to `dir`) or `base` (a ref, read
as `git diff --name-only <base>...HEAD`, with `uncommitted: true` to add the working tree and the
untracked files), and `ignore` patterns as the command's `--ignore`. naming both, or neither, is an
error result, and so is a ref git cannot read; the server goes on answering. the text block is the
paths one per line, or `run the full suite: <file> <why>` lines. the result also carries
`structuredContent`:

```
{"tests":["tests/session.test.ts"],"via":{"tests/session.test.ts":["src/store/session.ts"]},
 "total":3,"fullSuite":false,"reason":"","forced":[],"deletedTests":[]}
```

when the graph cannot answer for a file (a `package.json`, a deleted source file, the cases the
section above lists) `fullSuite` is `true`, `tests` is empty, `reason` names each file with its
why and `forced` lists them one by one. that is an answer, not an error: the harness runs
everything. the command and the tool call the same function, so they select the same files.

one measured run, on [react-formkit](https://github.com/dfedoryshchev/react-formkit) at
`5f9012b2e59f531faa708d680e7b52a88e15f685`: a change to
`src/validation/validators/common.validators.ts` selects 8 of its 38 test files (37 run by
`vitest run`, plus one type-only `*.test-d.tsx`). `vitest run` over the whole suite reported 140.85s
(37 test files, 776 tests); `vitest run` over the 8 selected
files reported 20.64s (137 tests). one run of each on one Windows machine, with the dependencies
already installed and the vitest duration as the figure; a file that more tests import,
`src/field/Field.tsx`, selects 25 of 38, so the saving depends on what the change touches.

what an agent does with this is the audit loop one file at a time: `hotspots` to find where the
risk sits, then `trace` on the file it is about to edit, then `risk` on the whole set of files
the change will touch. a high count is the signal to read the dependents first, or to insist on
a test, rather than to start typing; `testgap` says where that test would buy the most.

the runner i use is [agentweft](https://github.com/dfedoryshchev/agentweft), which starts an MCP
server as a subprocess and speaks the same line-delimited JSON-RPC. nothing above is specific to
it: the surface is five tools over stdio, and any MCP client can drive it.

an agent that runs `risk` before an edit and, on a risky verdict, parks the change for a person
with warpmap's output as the reason, from the command line and over MCP, is in
[examples/agent-parks-a-hot-edit.md](examples/agent-parks-a-hot-edit.md).

### where an agent edit is most likely to do damage

the files where an agent does damage are the ones where a person does: changed often, hard to
read, depended on widely, run by no test. `hazards` puts those facts side by side, with what the
repo gives an agent to work from, on a repo of three files whose busiest one was last changed by
an agent app:

```
$ warpmap hazards .
The top 10 hotspots with churn in the window, hottest first, beside the shipped files that depend on them, whether a test runs them (tested by: imports) and the agent commits that changed them. Not combined into a score.
  #1   1.000  churn=2   shipped=1   untested          agent>=1   src/busy.ts
  #2   0.042  churn=1   shipped=0   tested            agent>=0   src/use.ts
guardrails, at the root:
  tests: 1 test file
  ci config: absent
  type config: tsconfig.json
  lint config: absent
instruction files:
  AGENTS.md (56 bytes)
  CLAUDE.md (8 bytes)
  AGENTS.md is not read by Claude Code by default: CLAUDE.md sits on its path with no @AGENTS.md line (code.claude.com/docs/en/memory, "When Claude Code reads AGENTS.md")
agent footprint, a floor, not a share:
  at least 1 commit in the window names a known agent as author or in a Co-authored-by trailer; at least 1 of them changed a top hotspot
  Devin 1
  window: 2 commits in the last 6 months
  a squash merge keeps a trailer only when its message carries it over, and an agent that commits under a person's name with no trailer is not counted
```

the hazard rows are the `hotspots` ranking (same files, window and complexity measure) with churn in
the window, each beside its shipped dependents (the blast radius `trace` counts, tests left out),
whether a test runs it (a coverage report's lines when one is found, as `testgap` reads it, else a
test's import; `not in the graph` for a language the import graph does not parse) and how many
commits naming an agent changed it. nothing is combined into a score, and there is no readiness
level: the tool states what it found.

the guardrails are file names at the root of the analysed directory: test files counted from the
walk, then CI config (`.github/workflows/*.yml`, `.gitlab-ci.yml`, `.circleci/config.yml`,
`azure-pipelines.yml`, `Jenkinsfile`, `.buildkite/pipeline.yml`), type config (`tsconfig.json`,
`jsconfig.json`, `mypy.ini`, `pyrightconfig.json`, or a `[tool.mypy]` / `[tool.pyright]` table in
`pyproject.toml`) and lint config (eslint, biome, oxlint, ruff, flake8, pylint, golangci-lint, or a
`[tool.ruff]` / `[tool.pylint]` table). config kept only inside a package below the root reads as
absent.

the instruction files are every `AGENTS.md`, `CLAUDE.md`, `.cursorrules` and
`.github/copilot-instructions.md` the walk finds, with their size. Claude Code reads an `AGENTS.md`
only when no `CLAUDE.md`, `.claude/CLAUDE.md` or `CLAUDE.local.md` sits in the working directory or
above it, unless a `CLAUDE.md` imports it with an `@AGENTS.md` line (its
[memory docs](https://code.claude.com/docs/en/memory), "When Claude Code reads AGENTS.md"). so each
`AGENTS.md` with one of those in its directory or above it, up to the analysed directory, and no
`@AGENTS.md` line in the `CLAUDE.md` beside it, is named with the file that shadows it. a setting
can change that, and the tool cannot see the setting.

the agent footprint reads the same window as churn and counts a commit when its author, or a
`Co-authored-by` trailer in its message, is one of these addresses: `noreply@anthropic.com`
(Claude Code), `cursoragent@cursor.com` (Cursor), the `devin-ai-integration[bot]` app (Devin) and
the `copilot-swe-agent[bot]` app (the GitHub Copilot coding agent). automation bots such as
dependabot, renovate and github-actions are not agents and are never counted, and no author is
filtered out of churn. every count is a floor: a squash merge keeps a trailer only when its message
carries it over, an agent working under a person's name with no trailer leaves no mark, and an
agent not on the list is not seen. so the line says "at least", never a share of the commits.

`--json` prints the same as `tested_by`, `hazards` (each with `file`, `hotspot`, `score`, `churn`,
`shipped_dependents`, `tested` and `agent_commits_at_least`), `guardrails` (`name`, `found`),
`instruction_files` (`file`, `bytes`), `agents_md_shadowed` (`file`, `by`) and `agent_footprint`
(`at_least`, `in_hotspots_at_least`, `by_agent`, `window`). `report` carries the section as the last of
its lead signals, ranked on the report's own hotspots table, and the same object as `agent_hazards` in
its json.

### the risk map as agent instructions

an instruction file is read by every agent that opens the repo, with or without the MCP server.
`warpmap agents <dir>` prints the top hotspots (`-n`, default 5), each with its churn in the window,
its shipped dependents and whether a test runs it, under a line asking for care, a test run and a
local change. it states facts from the numbers `hazards` and `brief` already use; it has no rules,
severities or enforcement. the plain text goes to stdout; `--json` on `hazards` is the machine
form.

`-o AGENTS.md` writes the block between `<!-- warpmap:begin -->` and `<!-- warpmap:end -->`. a re-run
replaces only what sits between them and leaves every other line alone, another tool's block
included; a file with no block gets one appended; a file with one marker but not the other is left
untouched and the command exits 1.

Claude Code reads `AGENTS.md` only when no `CLAUDE.md`, `.claude/CLAUDE.md` or `CLAUDE.local.md`
sits in the directory or above it, unless that file imports it. when `-o` writes an `AGENTS.md`
with such a file in reach, one stderr line says so; an `@AGENTS.md` line in `CLAUDE.md` fixes it,
and warpmap never edits `CLAUDE.md`.

## a badge for your readme

`warpmap badge <dir>` prints a [shields.io endpoint](https://shields.io/badges/endpoint-badge)
document and nothing else, or writes it with `-o FILE`; shields draws the badge, warpmap draws
nothing:

```
{
  "schemaVersion": 1,
  "label": "untested",
  "message": "12 of 41 (29%)",
  "color": "orange"
}
```

the number is the one `testgap` and the report's untested row count: the source files no test runs,
out of the source files that are not tests. it reads a coverage report when the project holds one
and otherwise the files no test imports, so it says which of the two on stderr. a file tests import
only for their types is not counted. the colour follows the share: none is `brightgreen`, up to 10%
`green`, up to 25% `yellow`, up to 75% `orange`, above that `red`; a project with no source files
reads `no source files` in `lightgrey`.

host the file where shields can fetch it over https, for example the output of a CI step published
next to your pages, and point the badge at it:

```
![untested](https://img.shields.io/endpoint?url=https%3A%2F%2Fexample.com%2Fwarpmap-badge.json)
```

## what talks to the network

one command, so start with it. the binary links `net/http` and carries an api endpoint as a
literal string, because `explain` can narrate a hotspot through a hosted model. it sends a
request only when both `ANTHROPIC_API_KEY` and `WARPMAP_MODEL` are set; with either one empty it
prints a fixed offline summary and makes no request. a request is one prompt per narrated
hotspot, naming the file's path and three integers - churn, complexity and blast radius - plus
the model name, with the key as a header. no file contents go into it. `explain` is
deprecated and goes in 0.3.0.

everything else stays on the machine. no package under `internal/` except `internal/explain`
links a network stack, directly or transitively, and a test holds that line:
`linkage_test.go` lists each package's dependencies with `go list` and fails on any `net` or
`net/...`, and fails again if more than one package is allowed the exception. the file list
comes from `git ls-files` (and `git check-ignore`, to tell an ignored folder from an empty one)
and history from `git log`, each run as a local subprocess in the directory you pointed at or a
repo found under it, with `core.fsmonitor` and `log.showSignature` switched off and
`GIT_NO_LAZY_FETCH=1` set, so the repo's own config cannot make git start a hook or a
`gpg.program`, or fetch the objects a partial clone lacks. before each git call warpmap reads
the repo's git metadata the way git finds it - every `.git` from the directory up to the
filesystem root, the `gitdir:` line when `.git` is a file, `commondir`, and
`objects/info/alternates` under the git directory and the common one, alternates of alternates
included - and does not start git when any of them names a network path (`\\host\share` or
`//host/share`) or an absolute path outside the repository. on windows git opens such a path,
and opening it makes windows sign in to that host with your account; git for windows refuses a network `gitdir:`
from 2.55.0 unless `safe.directory` allows the repo, but not a network `commondir` or alternate. the command then runs as on a folder with
no git, and one stderr line per repository says which file named what. relative paths, the
kind submodules write and `git worktree add --relative-paths` writes, keep working; a linked
worktree whose `.git` file holds an absolute path is refused. this covers warpmap's own git
calls only, not the tools `collect` starts. `hotspots` and `ownership` also start
`lizard --csv` when lizard is on
your `PATH`. `collect` starts `gitleaks`, `lizard` and `jscpd`, each only when it is on your
`PATH`. `coverage --run`, and nothing else, starts your own coverage command, and with it your test suite, which may use the network as it likes.

two limits worth knowing. the test is about what warpmap links, not what a subprocess does:
warpmap starts `git`, the optional tools above when it finds them, your coverage command on
`--run`, and nothing else, and what
those do from there is outside it. and
the github action is a separate script, `ci/pr-ratchet.sh`, that runs on your runner: it calls
the github api with `curl` to write the pull request comment, and runs `git fetch` for the base
commit when the checkout does not already have it.

the receipt is one test:

```
$ go test -run TestAnalysisPackagesLinkNoNetworkStack .
```

## known limits

what the commands already say they cannot see, in one place:

- `tests`: a deleted source file forces `run the full suite`, because the graph is built from the
  files on disk and the base ref's graph is not rebuilt. a global setup file a runner config names
  is not detected, so a change there selects too little and says nothing. only changes under the
  directory it was given are read. see [the tests a change can break](#the-tests-a-change-can-break).
- the MCP server: the `tests` tool replies with `structuredContent`, while the server answers
  `initialize` with protocol version `2024-11-05`. the text block carries the selected paths, or the
  `run the full suite` lines; `via`, `total` and `deletedTests` are only in the structured part.
- `badge`: a project with no `.ts`, `.tsx`, `.js`, `.jsx` or `.py` file reads `no source files` in
  `lightgrey`, whatever else it holds.
- `agents -o`: the check for a `CLAUDE.md` that hides the written `AGENTS.md` looks in the output
  directory and in every directory above it, up to the filesystem root, so a `CLAUDE.md` outside
  the project can set off the stderr line.
- what a subprocess does is outside the no-network test; see
  [what talks to the network](#what-talks-to-the-network).

## why

most bugs in unfamiliar code come from not seeing what a change will ripple into. warpmap makes
"look before you leap" a command - and a CI gate.

## license

MIT. see [LICENSE](LICENSE); release notes are in [CHANGELOG.md](CHANGELOG.md).
