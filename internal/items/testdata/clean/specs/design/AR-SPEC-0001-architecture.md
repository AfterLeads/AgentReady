---
id: AR-SPEC-0001
type: architecture
title: Architecture
status: approved
satisfies: [AR-REQ-0001]
components:
  - {id: auth, responsibility: "Sessions and sign-in", depends_on: [], paths: ["services/auth/**"]}
---

## Context

A web service with sign-in.

## Components

One component, auth.

## Responsibilities

auth owns sessions.

## Dependencies

None.

## Data flow

Requests reach auth.

## Deployment

One container.

## Cross-cutting concerns

Structured logging.
