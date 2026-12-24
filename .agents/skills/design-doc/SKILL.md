---
name: design-doc
description: Decide whether a Storgo change needs an RFC, technical specification or implementation plan, then write the smallest useful set. Use before a new feature, structural refactor, complex bug fix, or a change to the protocol or stored data.
---

# Write a design document

1. Classify the change with the "Choosing design documents" table in
   `docs/CONTRIBUTING.md`. A small bug fix needs no document. Stop there if
   that is the case.
2. Search `docs/rfcs`, `docs/tech-specs`, `docs/plans` and `docs/ROADMAP.md`
   for an existing decision. Link it instead of restating it.
3. Read the code involved. Base claims on it and link to the files.
4. Write only what the table requires:

   | Document | Answers | Location |
   | --- | --- | --- |
   | RFC | What changes for the user, which options were weighed and why one won | `docs/rfcs/` |
   | Technical specification | Contracts, ownership, limits and failure handling | `docs/tech-specs/` |
   | Plan | Reviewable steps, acceptance checks and rollback | `docs/plans/` |

5. Name the file `NNNN-short-title.md`. Documents for one decision share its
   number. Use the next free number for a new decision.
6. Follow the layout of the most recent document of the same type.
7. Mark new documents as proposed. Only a maintainer accepts them.
8. Add each document to the list in `docs/README.md`.

Keep it short:

- Open with what changes for the user, not with background.
- State limits and what is out of scope.
- Give acceptance checks that someone can run and see fail.
- Leave out measurements you did not take. List open questions instead.

If the change affects a public contract or stored data, ask for review of the
document before writing the implementation.
