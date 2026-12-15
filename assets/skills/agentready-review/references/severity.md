# Severity

- **blocker:** violates a requirement, criterion, global rule or safety rule, or breaks the build.
- **major:** incorrect or missing behaviour, a missing test, an architectural violation.
- **minor:** a maintainability or clarity problem that does not change behaviour.
- **nit:** cosmetic.

`pass` needs no open blocker or major finding, every required checklist answered, the adversarial questions
answered, a passing run of your own at the reviewed head, a clean tree and an unchanged branch head.
`request_changes` needs at least one open blocker or major finding. `blocked` means the review cannot be done
(missing environment, unclear requirement) and opens an escalation or a question.
