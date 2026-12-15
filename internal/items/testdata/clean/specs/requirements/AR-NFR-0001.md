---
id: AR-NFR-0001
kind: nonfunctional
title: Sign-in latency
statement: "The sign-in endpoint MUST answer within {{param:auth.signin_p95_ms}} ms at the 95th percentile."
priority: should
status: approved
area: auth
source: {type: user}
category: performance
metric: "p95 latency of POST /signin"
target: "{{param:auth.signin_p95_ms}} ms"
measurement: "load test with 100 virtual users for 5 minutes"
acceptance:
  - {id: AR-AC-0002, text: "The load test reports a p95 at or below the target.", verify: {method: test, level: performance}}
---
