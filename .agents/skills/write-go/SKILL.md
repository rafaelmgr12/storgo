---
name: write-go
description: Write or change Go code in Storgo following the project's style, error handling, concurrency and testing rules. Use when implementing a feature, fixing a bug, refactoring or adding tests in any .go file.
---

# Write Go

1. Read `docs/go-style.md`. Use the package table in `AGENTS.md` to choose where
   the code belongs.
2. Read the target package, its tests and its callers. Reuse what exists before
   adding a function, type or dependency.
3. For a bug, first write a test that fails for the reported reason. For a
   feature, decide which behavior and failures the tests must prove.
4. Make the smallest change that solves the task. Leave unrelated code alone.
5. Before moving on, check what compilers and tests often miss:
   - Is every error returned or handled once, including close and sync errors?
   - Who stops each goroutine, and who waits for it?
   - Which sizes, counts and durations can a peer or client control?
   - Does cancellation release files and connections?
   - Does a closure capture a loop variable? Go 1.21 shares it.
6. Run the `verify-change` skill.
