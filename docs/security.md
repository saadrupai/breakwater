# Security and privacy

## It reads

- Files in your workspace: source, tests, build files, contracts, coverage reports. Folders your `.gitignore` excludes, dependency folders and build output are skipped.
- `git` history and diffs, read-only.

## It runs, only when you ask

- Your projects' own test commands (`qa_run_tests`, `/qa run`, `/qa-init`, `qa_test_changes`, `qa_mutate`, `qa_test_plan` with `run: true`). Treat this like running the tests yourself: use it on code you trust, ideally in a container.
- `docker compose` for throwaway environments (`qa_env`).
- Mutation testing runs in a temporary copy of the project, which is deleted afterwards.

Read-only tools (`qa_scan`, `qa_projects`, `qa_risks`, `qa_untested`, `qa_api`, `qa_changes`, `qa_contracts`, `qa_pact`, `qa_e2e`) execute nothing; `qa_smoke` only sends GET requests to a local app.

## It writes

- Only `.breakwater/` in your workspace (config, baseline, hook state, bug reports, release reports), plus temporary folders that it deletes.
- It never edits your source or test files. When Claude writes tests for you, a hook asks you to approve **every test file** before it's written.

## Network

- **No telemetry, no phone-home.** License keys are checked offline.
- `qa_smoke` sends GET requests **only to local addresses**, and only to the app's own origin.
- `qa_pact_verify` replays consumer interactions **only to local addresses** (the provider and its state endpoint), and only GET/HEAD/OPTIONS unless you pass `allow_writes`.
- `qa_api_probe` sends HTTP requests **only to local addresses** (`localhost`, `127.0.0.1`, `::1`, `*.localhost`); other hosts are refused. Auth tokens you pass are never printed.
- `qa_env` may pull container images from the registries named in your compose file. That's Docker doing its normal job, and the only network access Breakwater can trigger beyond localhost.
- Test suites you run may use the network if your tests do.

## Data safety

- The probe sends nothing that changes data unless you pass `allow_writes`. PUT, PATCH and DELETE are only sent with invalid input or unknown ids.
- `qa_env down` only removes environments Breakwater created (`breakwater-…`), with their volumes. Your own containers and volumes are never touched.
- Hooks never block your work; any error inside them is swallowed.
