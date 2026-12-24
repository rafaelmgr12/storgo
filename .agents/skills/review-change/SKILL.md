---
name: review-change
description: Review a Storgo diff, branch or pull request for bugs, broken project rules and missing tests. Use when the user asks for a code review or a second look before merging.
---

# Review a change

Review only. Do not edit files or post comments unless the user asks.

1. Read the description and the whole diff. For a PR in a stack, compare with
   its base branch, not `master`.
2. Read the callers and tests of the changed code before judging it.
3. Check the scope. If the change mixes domains or passes 300 lines without a
   reason, suggest where to split it.
4. Look for problems in this order:
   1. **Data.** Can unverified, partial or replaced bytes be published? Are
      errors from sync, close and cleanup kept?
   2. **Concurrency.** Does every goroutine stop and get waited for? Are there
      races, leaks or locks held during I/O?
   3. **Limits.** Are peer and client sizes bounded? Do network operations have
      deadlines and honor cancellation?
   4. **Compatibility.** Do old nodes, saved catalogs and the public `pkg/p2p`
      API still work?
   5. **Exposure.** Do logs or HTTP errors reveal object IDs, addresses or
      internal errors? Does an upload become shared without a selection?
   6. **Tests.** Would a test fail if the change were reverted? Are the failure
      paths covered?
   7. **Style and docs.** Check `docs/go-style.md` and the affected guides.
5. Confirm each finding in the code or with a test. Drop what you cannot
   support, or label it as a question.
6. Report the most serious findings first. For each one, give the file and line,
   what goes wrong, when it happens and a suggested fix. Mark whether it blocks
   the merge.
7. If you find nothing, say so and state what you did not check. Do not invent
   minor comments to fill the review.
