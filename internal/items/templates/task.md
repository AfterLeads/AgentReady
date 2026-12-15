---
id: {{id}}
feature: {{feature}}
title: {{title}}
depends_on: []
acceptance: []
components: []
scope: {paths: [], max_files: 12, max_lines: 400}
steps:
  - {id: S1, text: "Write failing tests named after the criteria."}
  - {id: S2, text: "<implement>"}
  - {id: S3, text: "Update the documentation."}
gates: {{gates}}
budget: {attempts: 3, minutes: 90}
cites: []
docs: required
---
<instructions and notes>
