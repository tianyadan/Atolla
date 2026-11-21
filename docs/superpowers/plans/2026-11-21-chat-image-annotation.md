# Chat Image Annotation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a send-before image annotation editor to both PC and mobile chat composers, with drawing, text, arrows, colors, undo/redo, touch support, and flattened image replacement.

**Architecture:** Each frontend owns a thin React editor around a dynamically imported, identically pinned Fabric.js dependency. Pure image sizing, filename, history, and pending-image replacement helpers remain outside Fabric so they are testable and keep the existing upload protocol unchanged.

**Tech Stack:** React 19, Fabric.js, Vite, Node test runner (PC), TypeScript/Vitest (mobile)

**Spec:** `docs/superpowers/specs/2026-11-21-chat-image-annotation-design.md`

## Global Constraints

- Edit only pending composer images; sent history remains read-only.
- PC and mobile share the same tool semantics and output contract.
- Output is flattened JPEG, quality 0.9, longest edge at most 1600px.
- Re-editing starts from the previously flattened image; old objects are not selectable.
- Fabric.js must be dynamically imported and absent from the initial chat bundle.
- No Go backend, relay API, database, or message attachment schema changes.
- Do not start or restart the Go backend.

## Review Focus

- Replacing one image must preserve its array position and clear stale upload/error state.
- Failed decode/export must leave the original File and preview URL usable.
- Mobile one-finger drawing must not scroll the page; two-finger gestures must not create strokes.
- A save in progress must be single-flight and cannot race removal, route changes, or agent switches.
- Closing the editor must dispose Fabric listeners and revoke only temporary URLs, never the active draft preview.

---

### Task 1: Pure annotation contracts and Fabric dependency

**Files:**
- Create: `web/src/imageAnnotation.test.js`
- Create: `web/src/imageAnnotation.js`
- Create: `remote-relay/web/src/utils/imageAnnotation.test.ts`
- Create: `remote-relay/web/src/utils/imageAnnotation.ts`
- Modify: `web/package.json`
- Modify: `web/package-lock.json`
- Modify: `remote-relay/web/package.json`
- Modify: `remote-relay/package-lock.json`

**Interfaces:**
- Produces PC: `fitAnnotationSize(width, height, maxEdge)`, `annotationFileName(name)`, `replacePendingAnnotation(items, localId, file, previewUrl)`, `HistoryStack`.
- Produces mobile: the same functions with `PendingImage` TypeScript types.
- Consumers: Tasks 2 and 3 editor/page integrations.

- [ ] **Step 1: Write failing helper tests in both frontends**

Cover literal expectations for 3200×1800 → 1600×900, no upscale, `screen.png` → `screen-annotated.jpg`, position-preserving replacement, clearing `uploaded/uploading/error`, missing-id no-op, history limit 50, undo/redo, and redo truncation after a new change.

- [ ] **Step 2: Run tests and verify RED**

Run PC: `node --test src/imageAnnotation.test.js`

Run mobile: `npm test -- src/utils/imageAnnotation.test.ts`

Expected: both fail because the helper modules do not exist.

- [ ] **Step 3: Implement the minimal pure helpers**

Keep browser globals out of the helpers. `replacePendingAnnotation` returns `{ next, replaced, previousPreviewUrl }` so the page can commit state before revoking the previous URL.

- [ ] **Step 4: Install the same pinned Fabric.js version in both frontends**

Use npm to resolve one stable Fabric 6.x version, pin the exact version in both package files, and update the correct lockfiles.

- [ ] **Step 5: Run helper tests and verify GREEN**

Run both commands from Step 2. Expected: all new tests pass.

- [ ] **Step 6: Commit**

Commit message: `feat(chat): add image annotation contracts`

### Task 2: PC image annotation editor and composer integration

**Files:**
- Create: `web/src/ImageAnnotationEditor.jsx`
- Modify: `web/src/ChatImageUI.jsx`
- Modify: `web/src/ManagedAgents.jsx`
- Modify: `web/src/App.css`
- Modify: `web/src/imageAnnotation.test.js`

**Interfaces:**
- Consumes Task 1 PC helper contracts.
- Produces `ImageAnnotationEditor({ sourceFile, sourceUrl, onCancel, onSave, onError })` and an `onEdit(localId)` path from `ChatAttachPreview`.

- [ ] **Step 1: Add failing tests for GIF eligibility and save single-flight state helpers**

Add pure functions `canEditPendingImage(item)` and `beginAnnotationSave(state)` to the Task 1 module. Assert GIF is rejected, upload/send state is rejected, and only the first concurrent save starts.

- [ ] **Step 2: Run PC tests and verify RED**

Run: `node --test src/imageAnnotation.test.js`

Expected: fail because the two functions are missing.

- [ ] **Step 3: Implement the minimal eligibility and single-flight helpers**

Use actual MIME/name checks and explicit `uploading`, `saving`, and `uploaded` state.

- [ ] **Step 4: Run PC tests and verify GREEN**

Run the command from Step 2. Expected: all PC annotation helper tests pass.

- [ ] **Step 5: Build the PC Fabric editor**

Dynamic-import Fabric only while open. Implement select, pencil, text input sheet, grouped line/triangle arrow, six colors, three widths, delete, 50-step history, keyboard shortcuts, wheel zoom, two-pointer zoom/pan, fit view, dirty-close confirmation, JPEG export, loading/error states, and complete Fabric disposal.

- [ ] **Step 6: Integrate pending preview editing**

Keep thumbnail click as preview. Add “编辑图片” only to pending-image lightbox, track the selected `localId`, replace the correct per-agent pending item after save, then revoke the previous URL. Disable editing during upload/send/save and show the GIF unsupported reason.

- [ ] **Step 7: Add responsive PC/editor styling**

Use the existing dark visual language, fixed save/cancel controls, SVG tool icons, safe minimum hit target 40px, scrollable narrow toolbar, and locked background scroll.

- [ ] **Step 8: Verify PC task**

Run: `node --test src/imageAnnotation.test.js && npm run lint && npm run build`

Expected: tests pass, lint has no new errors, build exits 0, and Fabric is emitted as a separate async chunk.

- [ ] **Step 9: Commit**

Commit message: `feat(desktop): edit pending chat images`

### Task 3: Mobile image annotation editor and chat integration

**Files:**
- Create: `remote-relay/web/src/components/ImageAnnotationEditor.tsx`
- Modify: `remote-relay/web/src/pages/ChatHistory.tsx`
- Modify: `remote-relay/web/src/index.css`
- Modify: `remote-relay/web/src/utils/imageAnnotation.test.ts`
- Modify: `remote-relay/web/src/utils/imageAnnotation.ts`

**Interfaces:**
- Consumes Task 1 mobile helper contracts.
- Produces a full-screen mobile `ImageAnnotationEditor` with the same save payload and tool semantics as PC.

- [ ] **Step 1: Add failing tests for mobile edit eligibility and replacement**

Assert active upload/GIF are rejected, edited File replacement retains `localId` and list order, and page-level cleanup can distinguish the old preview URL from the new active one.

- [ ] **Step 2: Run mobile test and verify RED**

Run: `npm test -- src/utils/imageAnnotation.test.ts`

Expected: fail on the new missing behavior.

- [ ] **Step 3: Implement the minimal mobile helpers and verify GREEN**

Run the command from Step 2. Expected: all mobile annotation helper tests pass.

- [ ] **Step 4: Build the mobile Fabric editor**

Match PC tools and flattened JPEG output. Use a full-screen safe-area layout, bottom text input sheet, pointer capture, one-finger drawing, two-pointer zoom/pan, system-back/visibility dirty confirmation, and cleanup on unmount.

- [ ] **Step 5: Integrate the mobile pending-image lightbox**

Expose “编辑图片” only for the selected pending item, replace the item after save, preserve image order and composer text, and retain current page-level cleanup behavior when leaving the agent.

- [ ] **Step 6: Add mobile editor styling**

Keep save/cancel fixed outside keyboard obstruction, use ≥44px touch targets, safe-area padding, a horizontally scrollable tool row, and `touch-action: none` only on the canvas surface.

- [ ] **Step 7: Verify mobile task**

Run: `npm test && npm run lint && npm run build`

Expected: all tests pass, lint has no new errors, TypeScript/Vite build exits 0, and Fabric is a separate async chunk.

- [ ] **Step 8: Commit**

Commit message: `feat(mobile): edit pending chat images`

### Task 4: Cross-platform regression and documentation closure

**Files:**
- Modify only if verification exposes a tested defect.

**Interfaces:**
- Consumes all earlier tasks.
- Produces a verified branch ready for review and integration.

- [ ] **Step 1: Verify no backend/API/schema changes**

Run: `git diff --name-only 69dcd3a..HEAD`

Expected: no files under `server/` or `remote-relay/server/`.

- [ ] **Step 2: Run full PC and mobile verification**

PC: `node --test src/*.test.js && npm run lint && npm run build`

Mobile: `npm test && npm run lint && npm run build`

Expected: all suites and builds pass; only pre-existing lint/build-size warnings remain.

- [ ] **Step 3: Inspect dynamic chunks and working tree**

Confirm Fabric is not part of the initial entry chunk, run `git diff --check`, and confirm no generated `dist` or temporary files are tracked.

- [ ] **Step 4: Commit verification-only fixes if any**

Commit message if needed: `fix(chat): harden image annotation flow`

