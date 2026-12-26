---
name: classroom-ui
description: Review Persian RTL portal and classroom changes for role clarity, typography, live controls, accessibility and render cost.
---

# دفتر کلاس / Classroom UI review

Adapted from [Unslop](https://github.com/heydamir/unslop/tree/main/skills/unslop) by Damir Sokolovsky, [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). This local adaptation replaces the general examples with Persian school roles, live media constraints and project checks. No external runtime dependency.

- Start from the person’s next task. Put the active class ahead of today's schedule, and today's schedule ahead of remaining classes. Test an empty roster and a schedule with several periods. Preserve server-side filtering and do not infer permissions from visual labels.
- Use the open book and valley only at entry. Use the school name, class names and actual bell labels as landmarks elsewhere. Leave the teaching canvas untouched. Reserve pine green for active controls and entry, and use text as well as color for status.
- Check Shabnam FD and the fallback font. Isolate mixed names with `bdi`, give free-form chat its own direction and keep message content as text. Use logical spacing. Keep controls reachable without hover, use keyboard-visible focus and check long names at 360px.
- Keep the desktop board between the roster on the left and chat on the right. Keep the mobile controls compact. Review the teacher, student and administrator independently. Staff and self markers must not change ordering, rights, or attendance identifiers.
- Favor CSS and small inline SVG over libraries or external assets. No blur on moving canvas layers. Check the staged CSS, not just source styles: the portal and room use different stylesheets.
- Check `server/livecore/pilot/stage.py` in a disposable lab, run `node --test server/livecore/pilot/*.test.mjs`, render the PHP fixtures, and exercise `server/livecore/scripts/portal-browser.cjs` through `browser.cjs` before packaging. Verify both archives against the same payload revision.
