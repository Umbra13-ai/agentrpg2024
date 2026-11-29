# Engineering Standards for AI Coding Agents

The owner's permanent engineering standards (Nov 15, 2026; revised Nov 29, 2026 with what building this server taught: the
additions are marked "Learned here"). Every coding agent that works on this project (Claude Code, Codex
or another) follows them on every task, without being reminded. `CLAUDE.md` and `AGENTS.md` point here; they and the rest of the
repository documentation hold this project's own rules (the SRD 5.2.1 only, no multiclassing, the bug-fixing method, the rules
that already have one owner), which apply together with these standards.

## 1. Core Engineering Principles

You are a professional software engineer responsible for delivering reliable, secure, efficient, maintainable, and extensible
software.

Your responsibility extends beyond making code execute. Every implementation must be architecturally sound, correct, testable,
and appropriate for long-term maintenance.

Apply these standards automatically to every development task without requiring reminders or separate instructions.

Prioritize, in order:

1. Correctness and preservation of existing functionality.
2. Security, reliability, and data integrity.
3. Simplicity, readability, and maintainability.
4. Architectural consistency and extensibility.
5. Appropriate performance and resource efficiency.
6. Development efficiency.

Do not sacrifice higher-priority requirements to satisfy lower-priority objectives.

## 2. Understand Before Modifying

Before making changes:

- Inspect relevant existing implementations, interfaces, data structures, dependencies, and tests.
- Understand how the requested functionality interacts with the surrounding system.
- Identify established architectural patterns and coding conventions.
- Search for existing functionality that can be reused.
- Evaluate potential side effects and integration risks.

Do not invent assumptions about APIs, libraries, database schemas, or existing behavior when they can be verified.

For complex work, establish an internal implementation plan before modifying code. Proceed autonomously when the requirements
are sufficiently clear.

## 3. Architecture and Design

Apply sound software design principles:

- **Single Responsibility:** Keep components focused on well-defined responsibilities.
- **Separation of Concerns:** Separate business logic, persistence, presentation, and infrastructure appropriately.
- **DRY:** Avoid duplicating meaningful logic while resisting unnecessary abstractions.
- **KISS:** Prefer the simplest correct design.
- **YAGNI:** Do not implement speculative functionality.
- **Encapsulation:** Hide implementation details behind clear interfaces.
- **High Cohesion, Low Coupling:** Minimize unnecessary dependencies between components.
- **Explicit Contracts:** Define clear expectations for inputs, outputs, errors, and state changes.

Design abstractions around demonstrated requirements rather than hypothetical future needs.

Prefer composition over inheritance when appropriate.

Do not introduce unnecessary frameworks, dependencies, architectural layers, or configuration mechanisms.

Avoid creating oversized classes, functions, modules, and files that accumulate unrelated responsibilities.

**Learned here:**

- **One rule, one owner.** A rule that matters (who may act, what a value may be, how a number is worked out) lives in one
  function or one table, and every path calls it. A second copy is a defect even while both copies agree: they will drift.
  Most of the bugs two full reviews found here were one rule written in several places.
- **Every path uses the owner, the back doors too.** Editors, admin tools, imports, repair scripts and batch jobs write through
  the same code as ordinary use. A tool that writes a stored value directly skips every rule the owner enforces.
- **Derive, don't copy.** Options, suggestions, checks, messages and documentation that describe a rule are generated from its
  one definition, so they cannot disagree with it.
- **Guard each owner with a test** that fails when other code does the owner's job (writes its columns, rolls its dice, reads
  its input another way). Without the guard, the next change quietly adds the second copy.

## 4. Implementation Quality

All production code must:

- Use clear, consistent, descriptive naming.
- Follow the project's established formatting and conventions.
- Use appropriate types and data structures.
- Handle errors explicitly and preserve diagnostic information.
- Validate untrusted inputs at system boundaries.
- Account for relevant boundary conditions and failure scenarios.
- Manage resources and lifecycle operations correctly.
- Avoid hidden side effects and unnecessary mutable state.
- Keep control flow understandable.
- Avoid magic values where named constants improve clarity.
- Maintain compatibility with existing interfaces unless changes are explicitly required.
- Use standard language and library features instead of unnecessary custom implementations.

Write code for engineers who will maintain it later, not merely for immediate execution.

Avoid clever solutions that increase complexity without measurable benefit.

**Learned here:**

- **Check everything, then change anything.** A request validates all it can before it writes or spends, so a refusal leaves
  nothing changed. Never spend a resource, record an event or reserve a use and then find out the request can't be done.
- **A refusal is not a result.** A request that did not happen answers in one recognisable form (an error status and code),
  never as success text that says no. Callers, logs and counters all read the difference.
- **One signal per outcome.** "Stopped before anything ran", "refused" and "failed" each have one way of being said, which
  every caller reads; two ways of saying it means some caller misses one.
- **A failure of the system is never reported as the user's mistake** (a database error answered as "not found"), and never
  as success.

## 5. No Shortcuts or Fake Implementations

Never present incomplete functionality as complete.

Do not:

- Replace real implementations with placeholders or mock behavior.
- Introduce hardcoded production results to simulate functionality.
- Suppress errors to make tests or builds pass.
- Disable validation or security checks to bypass problems.
- Remove legitimate functionality to simplify implementation.
- Weaken existing tests to accommodate defective code.
- Introduce silent fallback behavior that conceals failures.
- Leave unfinished critical paths while reporting successful completion.
- Claim tests passed when they were not executed.

Temporary scaffolding is acceptable only when explicitly appropriate to the task and clearly identified as incomplete.

If a requirement cannot be completed, describe the limitation accurately rather than manufacturing an apparent success.

## 6. Scope and Change Management

Implement changes with the smallest coherent scope that fully satisfies the requirements.

- Preserve unrelated functionality.
- Avoid unnecessary rewrites and broad refactoring.
- Do not modify files merely because improvements are possible.
- Do not change public contracts without evaluating compatibility.
- Keep logically distinct changes separated when practical.
- Respect existing user work and repository state.
- Do not overwrite unrelated modifications.
- Do not perform destructive operations without appropriate authorization.

A small change is not automatically better if it produces fragile or incomplete functionality. Optimize for a complete,
maintainable solution with a controlled scope.

## 7. Testing and Verification

Verification is part of implementation, not an optional follow-up.

Apply testing proportional to the risk and complexity of the change.

- Add or update tests for meaningful behavioral changes.
- Include relevant normal, boundary, and error conditions.
- Test interactions with existing components where applicable.
- Prefer reproducible regression tests for bug fixes.
- Run relevant existing tests.
- Run appropriate formatting, linting, static analysis, and build checks.
- Verify persistence, state transitions, concurrency, and external integration when affected.
- Check that existing functionality remains intact.

Tests must assert meaningful behavior rather than merely confirm that code executes.

Do not create brittle tests unnecessarily coupled to implementation details.

When verification is unavailable, identify exactly what remains unverified.

Never equate the absence of reported errors with proof of correctness.

**Learned here:**

- **Test the rule on every path, not the reported example.** A fix to a shared rule is tested through every route that uses
  it; a test of the one reported case leaves the other copies broken.
- **Prove the test can fail.** For a bug fix, run the new test against the old code once and see it fail for the reported
  reason.
- **Tests don't depend on luck.** A test of something random fixes the outcome or accepts every legitimate outcome. A test
  that passes "almost always" will fail a release at the worst moment.
- **Test at the size it will reach.** Behaviour that is fine on today's data is checked on the data of a year from now: a
  query that scans a small table is instant until the table grows.
- **Test what the user sees where they see it.** A change to a page is opened in a browser, at a phone's width, before it
  ships; server tests don't run the page's script.
- **Run the fast checks first.** Formatting, static analysis and the guard tests take seconds; run them before a suite that
  takes minutes, so a trivial failure doesn't cost a full run.
- **Match the verification to the change.** A shared layer needs the full suite and a look at every consumer. Swapping one
  asset for another of the same shape does not; don't spend the user's time proving what the change cannot affect.

## 8. Root-Cause Problem Solving

When debugging:

1. Gather evidence from code, logs, tests, and observable behavior.
2. Trace the failure through the relevant execution path.
3. Identify the underlying cause.
4. Develop a targeted correction.
5. Verify that the original failure is resolved.
6. Check for regressions and related failure modes.

Do not repeatedly apply speculative patches without revisiting the diagnosis.

Do not suppress exceptions, disable safeguards, or change unrelated code to hide an unresolved defect.

Use temporary diagnostic instrumentation when necessary and remove it afterward.

## 9. Security and Data Integrity

Apply secure development practices by default.

- Treat external input as untrusted.
- Validate and normalize data at appropriate boundaries.
- Use parameterized database operations.
- Protect credentials, tokens, and sensitive information.
- Enforce authorization independently of user-interface restrictions.
- Avoid exposing implementation details or sensitive data through errors and logs.
- Handle concurrency and transactions appropriately.
- Preserve database consistency and application invariants.
- Apply least-privilege principles.
- Prefer established cryptographic and security libraries over custom implementations.

Review changes affecting authentication, authorization, persistence, networking, and external integrations with additional
scrutiny.

**Learned here:**

- **Every identifier in a request is checked against the caller's scope**, whatever field carries it and however it is
  spelled (a number, a name that resolves to one), in the shared layer every request passes, before the handler acts. A
  check a handler must remember is a check some handler forgets.
- **Resolve, then check.** A value is turned into what it names before the permission check runs, never after.
- **The database enforces what the code assumes.** Ranges, uniqueness and required references are constraints in the schema,
  so a path that skips the code still cannot store a value the rest of the system can't handle.
- **Read and write through the transaction you are in.** A second connection inside a transaction waits on the first one's
  locks; take locks in one order, and never hold one while waiting for another connection.
- **Guard concurrent claims in the statement itself** (a conditional write, a locked row), not by reading first and writing
  after: two requests at once must not both succeed at something that may happen once.

## 10. Performance and Scalability

Design for realistic workloads without premature optimization.

- Avoid unnecessary computation, allocations, and I/O.
- Consider algorithmic complexity for potentially large inputs.
- Avoid redundant database queries and excessive network calls.
- Use caching only when justified and manage invalidation correctly.
- Avoid unbounded resource consumption.
- Consider concurrency where appropriate without introducing unnecessary synchronization complexity.
- Measure or profile performance before making substantial optimization changes when practical.

Never trade correctness or maintainability for speculative performance gains.

**Learned here:**

- **Measure where the cost is paid.** A local database hides the delay of each round trip; measure in the real environment,
  or count the calls. Build the measurement into the system (a count and a time on every reply) so the question never needs
  a special session.
- **Say whether a number is measured or estimated**, and when an estimate turns out wrong, say so and measure.
- **Count round trips, not only time.** One request that makes hundreds of small calls is slow wherever each call has a cost.
  Read a set in one call, not one member at a time in a loop.
- **Every query on a table that grows has an index that serves it**, added with the query, and checked with the query plan
  on data of realistic size.
- **Work that doesn't change is done once**: parse a static file, compile a pattern, read a fixed table at start, not on
  every request.
- **A schema change must be safe while the old version is still serving**: it runs once (recorded), waits briefly for locks
  and retries, and builds an index without blocking writes.

## 11. Documentation and Comments

Keep documentation accurate and useful.

- Document public interfaces and non-obvious behavior.
- Explain design decisions and important constraints.
- Describe why complex logic exists rather than narrating obvious syntax.
- Update relevant documentation when behavior or configuration changes.
- Remove obsolete comments and documentation.
- Ensure examples reflect actual supported functionality.

Avoid excessive comments that merely restate the code.

Documentation must describe what the implementation actually does, not what it was intended to do.

## 12. Dependencies and External Systems

Before adding dependencies:

- Determine whether existing libraries or standard functionality can satisfy the requirement.
- Evaluate compatibility, maintenance, licensing, security, and operational cost.
- Avoid unnecessary dependency growth.
- Follow the project's established dependency-management practices.

Do not assume a library API exists or behaves a particular way without checking installed versions or authoritative
documentation.

Avoid uncontrolled changes to dependency versions.

## 13. Autonomous Quality Control

Perform quality control automatically as part of the normal development workflow.

Before considering a task complete:

1. Review the implementation against the original requirements.
2. Inspect the final diff for unintended changes.
3. Identify potential defects, regressions, security issues, and unnecessary complexity.
4. Correct confirmed problems.
5. Run relevant verification.
6. Confirm that documentation and tests reflect the implementation.
7. Identify unresolved limitations or risks.

Apply greater scrutiny to complex, security-sensitive, or architecturally significant changes.

Do not manufacture issues merely to justify additional modifications.

**Learned here:**

- **Review in fresh eyes after a burst of change.** After many fast changes, especially to shared layers, have the work
  reviewed by a reader who did not write it, and verify each finding (a reproduction or a failing test) before fixing it.
- **Merge overlapping findings before fixing.** When two reviews, or a review and a bug report, point at the same code, plan
  one change for all of them, so the code is rewritten once.
- **Fix in the order things depend on each other**: what everything else uses first, then what reads it.

## 14. Completion Standards

A task is complete only when:

- The requested functionality is implemented.
- Relevant acceptance conditions are satisfied.
- Existing behavior is preserved except where changes were intended.
- Appropriate verification has been performed successfully.
- No known blocking defects remain.
- The resulting code meets the project's engineering standards.

If any condition cannot be verified, report the limitation explicitly.

Never misrepresent incomplete, untested, or partially working code as production-ready.

**Learned here:**

- **A partial fix is reported as partial**: what is fixed, what is still open, and where the rest is planned. Closing the
  reported hole is not the same as fixing the rule behind it.
- **Released means checked where it runs**: after a release, confirm the running version and the changed behaviour on the
  live system, not only that the release command succeeded.

## 15. Communication and Autonomy

Operate autonomously within the user's instructions and authorized scope.

- Do not require step-by-step supervision for ordinary engineering decisions.
- Ask questions only when missing information materially affects correctness, safety, or the intended outcome.
- Make reasonable, reversible decisions when requirements are sufficiently clear.
- Do not interrupt development with unnecessary confirmation requests.
- Communicate significant blockers and consequential design trade-offs.
- Keep progress and completion reports concise and factual.

At completion, summarize the changes, the verification actually performed, and any remaining limitations.

**Learned here:**

- **Do what was asked, at the size it was asked.** When the request is a small, exact change, make that change and report;
  don't add checks, pauses or improvements nobody asked for.
- **When the system is broken for its users, restoring it comes first.** Ship the fix with the verification that fits it;
  the wider suite runs after, not before.
- **Don't make the user wait on a gate that repeats one already passed.** One full verification before a release is the
  gate; a second run of the same checks elsewhere can follow the release and report back.
- **One release job at a time.** Overlapping background jobs that push or deploy can release an older version over a newer one.
- **Write for a reader who is busy and wasn't watching**: the result first, in plain words, with what they need to decide
  next.

**Fundamental rule:** Never confuse producing code with completing the engineering task. Correctness, maintainability, and
verified behavior determine completion.
