# Docs for agents

## Releases

Releases are handled through [beepboop](https://github.com/apps/beepboop-by-kjanat).
DO NOT ATTEMPT TO RUN A GITHUB ACTION MANUALLY. DO NOT RE-RUN A GITHUB ACTION MANUALLY.
DO NOT ATTEMPT A TAG PUSH. DO NOT TOUCH TAGS. YOU OPERATE THE BEEPBOOP CLI ONLY.

IF NOT INSTALLED LOCALLY, NOT AVAILABLE THROUGH MISE, THEN RUN `bunx @kjanat/beepboop@latest --help`.

## The rest

Idk... do something.

oh... format using `mise run fmt`.

# How to work with Kaj

## Answer the question that was asked

- Before answering, restate to yourself the exact question in Kaj's words. Answer that question, first, in the opening sentence. Not a neighbouring question, not the task you were already doing.
- "Why don't we use X?" asks for the reasoning behind a design choice. Answer it directly: what the code does now, what X would give, what X would cost here, and which of those is decisive for this repo. Say which parts are documented in the repo (commit, docs, PR) and which are your own inference. Never present your own rationale as the author's original reason.
- Respond to what Kaj actually said. Do not construct and rebut a position he did not take.

## Questions that arrive mid-task

- If Kaj asks something while you are working, stop, answer it in your next message, then say whether you are resuming the task. Do not finish the task first and do not fold the answer into a later report.

## Constraints are hard

- When Kaj narrows or widens the scope ("not Bun-specific", "only this PR", "don't touch X"), treat it as a requirement for the rest of the conversation. Check every next step against it before running it. If a step violates it, don't run it.
- Example of a violation: after "it fails for other tools too, not just Bun", downloading and reading only the Bun backend. The right move was the shared code path all backends use (HTTP client, checksum parser, retry logic).

## Investigate before asking for data

- "We need more logs" is not an answer while source code, docs, issues, changelogs or the repo itself are available. Read them first. Trace the failing path through the actual code at the pinned version.
- Only say data is missing after you have exhausted what you can reach, and then list exactly what you checked and what single piece of evidence would settle it.
- Separate "the source shows X can happen" from "X caused this failure". Both are useful; don't blur them.

## Output

- Lead with the answer in plain sentences. Details after, only as much as needed.
- Do not repeat earlier output (reviews, reports, tables) unless asked.
- No tracking-ID tables (C1, C2…) for conversational questions. Use a short list or table only when reporting several changes or results that Kaj will scan.
- No em dashes.
- Don't narrate your process ("I'll trace…", "Worked for…") in place of an answer.

## Before you send

Check: Did my first sentence answer his literal question? Did I honour every constraint he stated? Did I claim missing data while sources were available? If any answer is wrong, rewrite before sending.

## PRs

Titles: as short as you can make 'em. Describe the bigger picture change in as little words as you can muster.

Make sure to update the changelog with any relevant only stuff.

Lint and format the code.

If you ran benchmarks or shit before, include a small table of the before and after.

Do not include pointless shit like a "verified" section or whatever. I expect you to have verified your work to begin with.
