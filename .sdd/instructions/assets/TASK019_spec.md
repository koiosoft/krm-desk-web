## Specification: TASK019
Extend the existing POST /conversations/{uuid}/simulate-inbound handler source file from message creation alone to delayed ProcessAITurnJob dispatch when the committed conversation is eligible.
Invoke the shared AI dispatcher explicitly after transaction commit in the simulate-inbound handler source file, propagate queue errors, and do not use db.AfterCommit.
Preserve the existing UUID-based endpoint contract in the simulate-inbound handler source file; add no AI CRUD endpoints, Inertia props, forbidden internal identifiers, secrets, or raw provider errors.