---
id: AR-ADR-0001
title: Keep sessions in the database
status: accepted
date: "2026-12-01"
---

## Context

Sessions must survive restarts.

## Decision

Store sessions in the main database.

## Alternatives

- In-memory store: lost on restart.

## Consequences

One more table.

## Revisit when

Sign-ins exceed 1000 per second.
