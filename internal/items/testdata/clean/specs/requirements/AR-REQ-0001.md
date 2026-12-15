---
id: AR-REQ-0001
kind: functional
title: Limit concurrent sessions
statement: "When a user with {{param:auth.max_active_sessions}} active sessions signs in, the system MUST revoke the oldest session."
priority: must
status: approved
area: auth
source: {type: user, ref: "planning interview", by: owner}
rationale: "Stolen credentials must not allow unlimited parallel use."
baseline: new
subject: [session, limit]
acceptance:
  - {id: AR-AC-0001, text: "Given 5 active sessions, when the user signs in again, then 5 sessions remain and the oldest is revoked.", verify: {method: test, level: integration}}
links: {specs: [AR-SPEC-0001], decisions: [AR-ADR-0001]}
---
