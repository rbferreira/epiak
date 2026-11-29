# Implementation Plan: Incident Timeline

**Branch**: `incidents-timeline` | **Spec**: [spec.md](spec.md)

## Summary

Client only. `timeline-data.ts` gains `periodEvents` and `byDay` (day sections and the alternating
side); `incidents-data.ts` gains `view` in the URL state and `matchesFilter`, shared with
`resolvedList`. A new `IncidentTimeline` component (and CSS module) draws the line; `Incidents.tsx`
adds the `Segmented` and a query for `state=all`, enabled only in the timeline view. The overview's
footer link points at the timeline.

## Constitution Check

Light (no new request unless the view is chosen, no dependency); Translated (both catalogs); look
follows DESIGN.md tokens, square corners, color only on what is open.
