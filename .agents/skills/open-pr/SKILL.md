---
name: open-pr
description: Prepare a Storgo branch, commit and pull request in the project's format. Use when the user asks to commit, push, open a PR, write a PR description or split work into several PRs.
---

# Open a pull request

The rules are in the "Pull Requests" section of `docs/CONTRIBUTING.md`. Read it
first.

1. Check the scope with `git status --short` and `git diff master`. Leave out
   unrelated edits, local data and secrets.
2. Check the size with `git diff --shortstat <base>`. If the diff covers more
   than one domain or passes 300 lines, stop and propose a stack: one line per
   PR with its purpose, files and rough size.
3. Run the `verify-change` skill and keep the exact results.
4. Create a branch named `type/short-description` if you are on `master`.
5. Stage files by name. Commit with `type(scope): result`, and use the commit
   body for the reason when the title does not give it.
6. Write the description from `.github/pull_request_template.md`:
   - Start with why, in one or two sentences.
   - Describe behavior and decisions under Changes.
   - Under Verification, list only commands you ran in this session, with the
     platform and result. List skipped checks with the reason.
   - Remove the comments and any empty section.
7. For a stack, add `[n/m]` to the title, set the base to the previous branch
   and say "Stacked on #N. Review the diff against that branch."
8. Push and open the PR only if the user asked for it. Otherwise show the title
   and description.
9. After opening it, check CI. Report failures with their cause. Do not merge.
10. Answer review comments with new commits, not a rewritten branch.
