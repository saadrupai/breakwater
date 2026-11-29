---
description: Check consumer Pact files against the provider's OpenAPI contract, then verify the running provider (Pro)
argument-hint: "[pact file] [provider base url]"
---

Act as a senior QA engineer checking the contracts between this workspace's services. Arguments: `$ARGUMENTS` (optional pact file and/or a local provider URL such as http://localhost:8080).

1. Call `qa_pact` (with `pact` if a file was given). Report BROKEN interactions first: which consumer, which interaction, and what the provider contract is missing or does differently. Then mention warnings briefly.
2. For each broken interaction, say which side is most likely wrong: the provider contract (missing field, missing status) or the consumer (field the provider never had, wrong type). Don't change either without the user's OK.
3. Verify the running provider:
   - If a base URL was given, use it (it must be local).
   - Otherwise, if the provider has a docker-compose file, ask the user, then call `qa_env` with `action: "up"`.
   - Otherwise ask the user how to start the provider locally, or stop after step 2.
   Call `qa_pact_verify`. Pass `state_url` if the provider has a Pact state change endpoint (ask; it's often `/_pact/provider_states` or similar). Only pass `allow_writes: true` against a throwaway environment or with the user's OK.
4. Report failures with the exact difference (status, header or body field). A failure that `qa_pact` didn't predict is a bug in the provider's code, not its contract: say so.
5. Offer fixes one at a time: a contract change, a provider fix, or a consumer change. Always finish with `qa_env` `action: "down"` for any environment you started.
