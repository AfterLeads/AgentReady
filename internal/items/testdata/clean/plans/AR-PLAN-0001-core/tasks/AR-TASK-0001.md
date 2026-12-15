---
id: AR-TASK-0001
feature: AR-FEAT-0001
title: Revoke the oldest session at the limit
acceptance: [AR-AC-0001, AR-AC-0002]
components: [auth]
scope: {paths: ["services/auth/session/**"], max_files: 12, max_lines: 400}
steps:
  - {id: S1, text: "Write failing tests named after AR-AC-0001."}
  - {id: S2, text: "Implement revocation."}
gates: [build, unit]
cites: ["AR-SPEC-0001#components"]
docs: required
---
