import { createSourceBrowser, safeSourceUrl } from "./source_browser.js";
import { createProviderSettings } from "./provider_settings.js";
import { createDiscoveryReview } from "./discovery_review.js";
import { createIngestController } from "./ingest_controller.js";
import { createApiClient } from "./api_client.js";
import { createProposalReview } from "./proposal_review.js";
import { createGraphWorkspace } from "./graph_workspace.js";
import {
  compactEvidenceText,
  evidenceActionLabel,
  evidenceSourceLabel,
  evidenceSourceLocation,
  initialReaderState,
  reduceReaderState,
} from "./reader_workspace.js";
import {
  providerCapabilities,
  nextActionPresentation,
  providerPresentation,
  searchAvailabilityPresentation,
} from "./provider_readiness.js";
import {
  searchMethodSummary,
  searchResultMetric,
} from "./search_results.js";
import { buildCompleteSemanticIndex } from "./semantic_index.js";
import { initialShellState, queueBadge, reduceShellState } from "./ui_shell.js";

// --- Config (fetched from backend) ---

let uiConfig = {
  labelZoomThreshold: 1.5,
  semanticNeighbors: 3,
  maxSemanticNeighbors: 8,
  vaultSwitchEnabled: false,
  youtubeAvailable: null,
};

// --- Application shell ---

const addSourceButton = document.getElementById("add-source-btn");
const sourcePanel = document.getElementById("source-panel");
const sourcePanelClose = document.getElementById("source-panel-close");
const navigationToggle = document.getElementById("nav-toggle");
const workspaceCollapse = document.getElementById("workspace-collapse");
const primaryNavigation = document.getElementById("primary-nav");
const vaultTools = document.getElementById("vault-tools");
const vaultMenuButton = document.getElementById("vault-menu-btn");
const vaultMenu = document.getElementById("vault-menu");
const vaultSwitchButton = document.getElementById("vault-switch-btn");
const vaultSwitchModal = document.getElementById("vault-switch-modal");
const vaultSwitchClose = document.getElementById("vault-switch-close");
const vaultSwitchCancel = document.getElementById("vault-switch-cancel");
const vaultSwitchConfirm = document.getElementById("vault-switch-confirm");
const vaultSwitchStatus = document.getElementById("vault-switch-status");
const appTopbar = document.getElementById("topbar");
const appWorkspace = document.getElementById("workspace");
const appMain = document.getElementById("main");
const knowledgeLayout = document.getElementById("knowledge-layout");
const knowledgeToolbar = document.querySelector(".knowledge-toolbar");
const wikiPageSidebar = document.getElementById("sidebar");
const pageListToggle = document.getElementById("page-list-toggle");
const mobileNavigation = globalThis.matchMedia("(max-width: 780px)");
let shellState = initialShellState();
let graphMaximized = false;

function renderShell() {
  const isMobile = mobileNavigation.matches;
  sourcePanel.classList.toggle("hidden", !shellState.sourceOpen);
  addSourceButton.setAttribute("aria-expanded", String(shellState.sourceOpen));
  vaultMenu.classList.toggle("hidden", !shellState.toolsOpen);
  vaultMenuButton.setAttribute("aria-expanded", String(shellState.toolsOpen));
  primaryNavigation.classList.toggle(
    "is-open",
    isMobile && shellState.navigationOpen,
  );
  appWorkspace.classList.toggle(
    "navigation-collapsed",
    !isMobile && shellState.navigationCollapsed,
  );
  knowledgeLayout.classList.toggle(
    "sidebar-hidden",
    shellState.pageListCollapsed,
  );
  navigationToggle.setAttribute(
    "aria-expanded",
    String(shellState.navigationOpen),
  );
  const navigationLabel = shellState.navigationOpen
    ? "Close workspace navigation"
    : "Open workspace navigation";
  navigationToggle.setAttribute(
    "aria-label",
    navigationLabel,
  );
  navigationToggle.title = navigationLabel;
  navigationToggle.textContent = shellState.navigationOpen ? "×" : "☰";
  const collapseLabel = shellState.navigationCollapsed
    ? "Expand workspace navigation"
    : "Collapse workspace navigation";
  workspaceCollapse.setAttribute(
    "aria-expanded",
    String(!shellState.navigationCollapsed),
  );
  workspaceCollapse.setAttribute("aria-label", collapseLabel);
  workspaceCollapse.title = collapseLabel;
  workspaceCollapse.textContent = shellState.navigationCollapsed ? "›" : "‹";
  pageListToggle.setAttribute(
    "aria-expanded",
    String(!shellState.pageListCollapsed),
  );
  const pageListLabel = shellState.pageListCollapsed
    ? "Expand wiki pages"
    : "Collapse wiki pages";
  pageListToggle.setAttribute("aria-label", pageListLabel);
  pageListToggle.title = pageListLabel;
  pageListToggle.textContent = shellState.pageListCollapsed ? "›" : "‹";
  wikiPageSidebar.setAttribute(
    "aria-hidden",
    String(shellState.pageListCollapsed),
  );
  primaryNavigation.inert = graphMaximized ||
    (isMobile ? !shellState.navigationOpen : shellState.navigationCollapsed);
  workspaceCollapse.inert = graphMaximized;
  pageListToggle.inert = graphMaximized;
  wikiPageSidebar.inert = graphMaximized || shellState.pageListCollapsed;
  sourcePanel.inert = graphMaximized || !shellState.sourceOpen;
  appTopbar.inert = graphMaximized || shellState.sourceOpen;
  knowledgeToolbar.inert = graphMaximized;
  appWorkspace.inert = shellState.sourceOpen;
  appMain.inert = isMobile && shellState.navigationOpen;
}

function updateShell(action) {
  shellState = reduceShellState(shellState, action);
  renderShell();
}

function setShellQueueCount(id, count, singular, plural) {
  const badge = document.getElementById(id);
  const presentation = queueBadge(count, singular, plural);
  badge.textContent = presentation.text;
  badge.setAttribute("aria-label", presentation.label);
  badge.classList.toggle("hidden", presentation.hidden);
}

addSourceButton.addEventListener("click", () => {
  updateShell({ type: "toggle-source" });
  if (shellState.sourceOpen) {
    queueMicrotask(() =>
      document.querySelector('[data-source-choice="file"]').focus()
    );
  }
});

sourcePanelClose.addEventListener("click", () => {
  updateShell({ type: "close-source" });
  addSourceButton.focus();
});

navigationToggle.addEventListener("click", () => {
  updateShell({ type: "toggle-navigation" });
});

workspaceCollapse.addEventListener("click", () => {
  updateShell({ type: "toggle-navigation-collapse" });
});

primaryNavigation.addEventListener("click", (event) => {
  if (event.target.closest(".nav-item")) {
    updateShell({ type: "dismiss" });
  }
});

vaultMenuButton.addEventListener("click", () => {
  updateShell({ type: "toggle-tools" });
});

vaultMenu.addEventListener("click", () => {
  updateShell({ type: "close-tools" });
});

document.addEventListener("click", (event) => {
  if (shellState.toolsOpen && !vaultTools.contains(event.target)) {
    updateShell({ type: "close-tools" });
  }
});

vaultTools.addEventListener("focusout", () => {
  queueMicrotask(() => {
    if (shellState.toolsOpen && !vaultTools.contains(document.activeElement)) {
      updateShell({ type: "close-tools" });
    }
  });
});

document.addEventListener("keydown", (event) => {
  if (event.key !== "Escape") return;
  if (shellState.sourceOpen) {
    updateShell({ type: "close-source" });
    addSourceButton.focus();
  } else if (shellState.toolsOpen) {
    updateShell({ type: "close-tools" });
    vaultMenuButton.focus();
  } else if (shellState.navigationOpen) {
    updateShell({ type: "close-navigation" });
    navigationToggle.focus();
  }
});

renderShell();
mobileNavigation.addEventListener("change", renderShell);

async function fetchConfig() {
  try {
    const res = await fetch("/api/config");
    if (res.ok) {
      const data = await res.json();
      uiConfig = { ...uiConfig, ...data };
    }
  } catch {
    // Use defaults if endpoint not available
  }
  applyConfig();
}

function applyConfig() {
  const slider = document.getElementById("semantic-neighbours-slider");
  slider.max = uiConfig.maxSemanticNeighbors;
  slider.value = Math.min(
    uiConfig.semanticNeighbors,
    uiConfig.maxSemanticNeighbors,
  );
  document.getElementById("semantic-neighbours-value").textContent =
    slider.value;
  vaultSwitchButton.classList.toggle(
    "hidden",
    !uiConfig.vaultSwitchEnabled,
  );
  document.getElementById("vault-session-actions").classList.toggle(
    "hidden",
    !uiConfig.vaultSwitchEnabled,
  );
  ingestController.render();
}

// --- API helpers ---

const { api, beginOperation, consumeSse } = createApiClient({
  onMutation: () => refreshProviderUsage(),
});

function showModalDialog(dialog, initialFocus, explicitReturnTarget) {
  if (dialog.open) return;
  const activeElement = document.activeElement;
  const returnTarget = explicitReturnTarget instanceof HTMLElement
    ? explicitReturnTarget
    : vaultMenu.contains(activeElement)
    ? vaultMenuButton
    : activeElement;
  if (returnTarget instanceof HTMLElement) {
    modalReturnTargets.set(dialog, returnTarget);
  }
  dialog.showModal();
  initialFocus?.focus({ preventScroll: true });
}

function closeModalDialog(dialog) {
  if (dialog.open) dialog.close();
}

function bindModalDismissal(dialog, dismiss) {
  dialog.addEventListener("click", (event) => {
    if (event.target === dialog) dismiss();
  });
  dialog.addEventListener("cancel", (event) => {
    event.preventDefault();
    dismiss();
  });
}

const modalReturnTargets = new WeakMap();

document.querySelectorAll("dialog").forEach((dialog) => {
  dialog.addEventListener("close", () => {
    const returnTarget = modalReturnTargets.get(dialog);
    modalReturnTargets.delete(dialog);
    if (
      returnTarget?.isConnected && !returnTarget.disabled &&
      !returnTarget.closest("[inert]")
    ) {
      returnTarget.focus({ preventScroll: true });
    }
  });
});

const confirmationModal = document.getElementById("confirmation-modal");
const confirmationTitle = document.getElementById("confirmation-title");
const confirmationDescription = document.getElementById(
  "confirmation-description",
);
const confirmationCancel = document.getElementById("confirmation-cancel");
const confirmationAccept = document.getElementById("confirmation-accept");
let resolveConfirmation = null;

function finishConfirmation(confirmed) {
  const resolve = resolveConfirmation;
  resolveConfirmation = null;
  closeModalDialog(confirmationModal);
  resolve?.(confirmed);
}

function confirmOperation(
  { title, description, actionLabel, tone = "primary" },
) {
  if (resolveConfirmation) finishConfirmation(false);
  confirmationTitle.textContent = title;
  confirmationDescription.textContent = description;
  confirmationAccept.textContent = actionLabel;
  confirmationAccept.dataset.tone = tone;
  return new Promise((resolve) => {
    resolveConfirmation = resolve;
    showModalDialog(confirmationModal, confirmationCancel);
  });
}

confirmationCancel.addEventListener("click", () => finishConfirmation(false));
confirmationAccept.addEventListener("click", () => finishConfirmation(true));
bindModalDismissal(confirmationModal, () => finishConfirmation(false));

const appNotification = document.getElementById("app-notification");
const appNotificationMessage = document.getElementById(
  "app-notification-message",
);

function showNotification(message, tone = "info") {
  appNotificationMessage.textContent = message;
  appNotification.dataset.tone = tone;
  appNotification.setAttribute("role", tone === "error" ? "alert" : "status");
  appNotification.classList.remove("hidden");
}

document.getElementById("app-notification-close").addEventListener(
  "click",
  () => appNotification.classList.add("hidden"),
);

function setActionLabel(button, label) {
  const element = button.querySelector(".action-label");
  if (element) element.textContent = label;
  else button.textContent = label;
}

let vaultSwitchInProgress = false;

function closeVaultSwitchModal() {
  if (vaultSwitchInProgress) return;
  closeModalDialog(vaultSwitchModal);
  vaultSwitchStatus.textContent = "";
}

function setVaultSwitchBusy(busy) {
  vaultSwitchInProgress = busy;
  vaultSwitchClose.disabled = busy;
  vaultSwitchCancel.disabled = busy;
  vaultSwitchConfirm.disabled = busy;
  vaultSwitchConfirm.textContent = busy
    ? "Closing vault…"
    : "Close and choose another";
}

async function waitForVaultChooser() {
  for (let attempt = 0; attempt < 120; attempt++) {
    await new Promise((resolve) => setTimeout(resolve, 250));
    try {
      const response = await fetch("/api/status", { cache: "no-store" });
      const data = await response.json();
      if (data.status === "choosing-vault") {
        location.replace("/");
        return;
      }
    } catch {
      // The application and chooser briefly exchange the loopback port.
    }
  }
  throw new Error("Synthesis could not return to the vault chooser");
}

vaultSwitchButton.addEventListener("click", () => {
  vaultSwitchStatus.textContent = "";
  showModalDialog(vaultSwitchModal, vaultSwitchCancel);
});
vaultSwitchClose.addEventListener("click", closeVaultSwitchModal);
vaultSwitchCancel.addEventListener("click", closeVaultSwitchModal);
bindModalDismissal(vaultSwitchModal, closeVaultSwitchModal);
vaultSwitchConfirm.addEventListener("click", async () => {
  if (semanticRebuildActive || ingestController.active) {
    vaultSwitchStatus.textContent =
      "Stop the active ingest or semantic-index build before switching vaults.";
    return;
  }
  setVaultSwitchBusy(true);
  vaultSwitchStatus.textContent =
    "Closing this vault safely and opening the vault chooser…";
  const finishOperation = beginOperation("Closing the current vault…");
  let switchAccepted = false;
  try {
    await api("vault/switch", { body: "{}", method: "POST" });
    switchAccepted = true;
    await waitForVaultChooser();
  } catch (error) {
    vaultSwitchStatus.textContent = error.code === "BUSY"
      ? "Synthesis is busy. Finish or stop the active operation, then try again."
      : switchAccepted
      ? "The vault closed, but the chooser did not become available. Restart Synthesis to reopen it."
      : `${error.message}. This vault remains open.`;
    setVaultSwitchBusy(false);
    finishOperation();
  }
});

async function refreshShellCounts() {
  const [reviews, discoveries] = await Promise.allSettled([
    api("proposals"),
    api("discoveries?limit=1"),
  ]);
  if (reviews.status === "fulfilled") {
    pendingReviewCount = reviews.value.proposals?.length ?? 0;
    renderNextAction();
    setShellQueueCount(
      "review-count",
      reviews.value.proposals?.length ?? 0,
      "pending review",
      "pending reviews",
    );
  }
  if (discoveries.status === "fulfilled") {
    pendingDiscoveryCount = discoveries.value.total ?? 0;
    setShellQueueCount(
      "discoveries-count",
      pendingDiscoveryCount,
      "open synthesis proposal",
      "open synthesis proposals",
    );
    renderConnectionProposalAction();
  }
}

const rebuildCatalogueButton = document.getElementById(
  "rebuild-catalogue-btn",
);
const verifyVaultButton = document.getElementById("verify-vault-btn");
const rebuildSemanticButton = document.getElementById("rebuild-semantic-btn");
const searchReadiness = document.getElementById("search-readiness");
const searchReadinessTitle = document.getElementById(
  "search-readiness-title",
);
const searchReadinessDetail = document.getElementById(
  "search-readiness-detail",
);
const searchSemanticAction = document.getElementById(
  "search-semantic-action",
);
let semanticRebuildActive = false;
let semanticRebuildStopRequested = false;

async function verifyVault() {
  verifyVaultButton.disabled = true;
  setActionLabel(verifyVaultButton, "Verifying…");
  const finishOperation = beginOperation(
    "Verifying authoritative vault files…",
  );
  try {
    const data = await api("verify");
    showNotification(
      `Vault verified: ${data.verification.noteCount} wiki pages, ` +
        `${data.verification.sourceCount} sources, and ` +
        `${data.verification.provenanceCount} provenance links are healthy.`,
    );
  } catch (error) {
    showNotification(`Vault verification failed: ${error.message}`, "error");
  } finally {
    finishOperation();
    verifyVaultButton.disabled = false;
    setActionLabel(verifyVaultButton, "Verify vault");
  }
}

verifyVaultButton.addEventListener("click", verifyVault);

function renderSemanticRebuildButton() {
  if (semanticRebuildActive) {
    rebuildSemanticButton.disabled = semanticRebuildStopRequested;
    setActionLabel(
      rebuildSemanticButton,
      semanticRebuildStopRequested
        ? "Stopping after current batch..."
        : "Stop after current batch",
    );
    rebuildSemanticButton.title = semanticRebuildStopRequested
      ? "Semantic indexing will stop when the current bounded batch finishes"
      : "Stop semantic indexing after the current bounded batch";
    return;
  }

  const semanticIndex = providerState.semanticIndex;
  rebuildSemanticButton.disabled = !providerCapabilities(
    providerState.phase,
    semanticIndex,
  ).modelActions;
  setActionLabel(
    rebuildSemanticButton,
    semanticIndex?.complete
      ? "Semantic index ready"
      : semanticIndex?.embedded > 0
      ? "Resume semantic index"
      : "Build semantic index",
  );
  rebuildSemanticButton.title = semanticIndex?.complete
    ? "Semantic search and connection state cover the whole wiki"
    : "Build or resume semantic search and connection state for the whole wiki";
}

async function rebuildCatalogue() {
  const confirmed = await confirmOperation({
    title: "Rebuild catalogue?",
    description:
      "Accepted Markdown and sources stay intact. Embeddings, semantic connections, pending proposals, and discovery review state are reset.",
    actionLabel: "Rebuild catalogue",
  });
  if (!confirmed) return;

  rebuildCatalogueButton.disabled = true;
  setActionLabel(rebuildCatalogueButton, "Rebuilding…");
  const finishOperation = beginOperation(
    "Rebuilding the vault catalogue…",
  );
  try {
    const data = await api("rebuild", {
      method: "POST",
      body: JSON.stringify({ confirm: "REBUILD" }),
    });
    await Promise.all([loadNoteList(), loadGraph()]);
    showNotification(
      `Rebuilt ${data.rebuild.noteCount} wiki pages from ` +
        `${data.rebuild.sourceCount} sources. Keyword search and explicit ` +
        "wiki links are ready. Use Build semantic index to restore semantic search and proximity suggestions.",
    );
  } catch (error) {
    showNotification(error.message, "error");
  } finally {
    finishOperation();
    rebuildCatalogueButton.disabled = false;
    setActionLabel(rebuildCatalogueButton, "Rebuild catalogue");
  }
}

rebuildCatalogueButton.addEventListener("click", rebuildCatalogue);

async function rebuildSemanticIndex() {
  if (semanticRebuildActive) {
    semanticRebuildStopRequested = true;
    renderSemanticRebuildButton();
    renderSearchAvailability();
    return;
  }

  const confirmed = await confirmOperation({
    title: "Build semantic index?",
    description:
      "Relevant wiki text will be sent to the explicitly selected embedding provider. Synthesis works in safe batches of up to 20 pages; use Stop after current batch to pause.",
    actionLabel: "Build semantic index",
  });
  if (!confirmed) return;

  semanticRebuildActive = true;
  semanticRebuildStopRequested = false;
  renderSemanticRebuildButton();
  renderSearchAvailability();
  const finishOperation = beginOperation(
    "Building the semantic index…",
  );
  try {
    const result = await buildCompleteSemanticIndex(async (limit) => {
      const current = providerState.semanticIndex;
      const progress = current?.total > 0
        ? `Indexed ${current.embedded} of ${current.total} wiki pages; continuing…`
        : "Building the semantic index…";
      const data = await api("semantic-index/rebuild", {
        method: "POST",
        body: JSON.stringify({
          confirm: "REBUILD SEMANTIC INDEX",
          limit,
        }),
        progress: { message: progress },
      });
      return data.semanticIndex;
    }, {
      shouldStop: () => semanticRebuildStopRequested,
      onProgress: (status) => {
        providerState = { ...providerState, semanticIndex: status };
        renderSearchAvailability();
      },
    });
    const status = result.status;
    await Promise.all([refreshProviderMode(), loadGraph()]);
    showNotification(
      status.complete
        ? `Semantic index ready for ${status.total} wiki pages; ${status.links} mutual proximity links were rebuilt.`
        : `Stopped safely after indexing ${status.embedded} of ${status.total} wiki pages. Choose Resume semantic index to continue with the remaining ${status.remaining}.`,
    );
  } catch (error) {
    showNotification(error.message, "error");
  } finally {
    finishOperation();
    semanticRebuildActive = false;
    semanticRebuildStopRequested = false;
    renderSemanticRebuildButton();
    renderSearchAvailability();
  }
}

rebuildSemanticButton.addEventListener("click", rebuildSemanticIndex);
searchSemanticAction.addEventListener("click", rebuildSemanticIndex);

const undoIngestButton = document.getElementById("undo-ingest-btn");

async function undoIngest() {
  const confirmed = await confirmOperation({
    title: "Undo latest ingest?",
    description:
      "Pages it created will leave the live wiki and pages it changed will return to their prior revisions. Immutable sources and revision history are retained.",
    actionLabel: "Undo latest ingest",
    tone: "danger",
  });
  if (!confirmed) return;

  undoIngestButton.disabled = true;
  setActionLabel(undoIngestButton, "Undoing…");
  const finishOperation = beginOperation("Undoing the latest ingest…");
  try {
    const data = await api("ingest/undo", {
      method: "POST",
      body: JSON.stringify({ confirm: "UNDO" }),
    });
    const warnings = [...(data.undo.warnings || [])];
    try {
      await Promise.all([loadNoteList(), loadGraph()]);
    } catch (_error) {
      warnings.push("Reload the page to refresh the wiki view");
    }
    const indexWarning = data.undo.indexUpdated
      ? ""
      : " The wiki index could not be refreshed; use Rebuild.";
    showNotification(
      `Undid “${data.undo.sourceTitle}”: restored ` +
        `${data.undo.restoredCount} and removed ${data.undo.removedCount} ` +
        `live wiki pages.${indexWarning}` +
        (warnings.length ? ` ${warnings.join(". ")}.` : ""),
    );
  } catch (error) {
    showNotification(error.message, "error");
  } finally {
    finishOperation();
    undoIngestButton.disabled = false;
    setActionLabel(undoIngestButton, "Undo latest ingest");
  }
}

undoIngestButton.addEventListener("click", undoIngest);

// --- State ---

let currentNotes = [];
let appliedSourceCount = null;
let connectionsExplored = false;
let pendingReviewCount = 0;
let pendingDiscoveryCount = 0;
// --- Note list ---

async function loadNoteList() {
  const data = await api("notes");
  currentNotes = data.notes ?? [];
  void refreshAppliedSourceCount();
  const list = document.getElementById("note-list");
  const pageCount = document.getElementById("page-count");
  document.getElementById("note-list-heading").textContent = "Wiki pages";
  const searchMethod = document.getElementById("search-method");
  searchMethod.textContent = "";
  searchMethod.classList.add("hidden");
  const emptyHeading = readerEmpty.querySelector("h2");
  const emptyCopy = readerEmpty.querySelector("h2 + p");
  list.replaceChildren();
  pageCount.textContent = String(currentNotes.length);
  pageCount.setAttribute(
    "aria-label",
    `${currentNotes.length} wiki page${currentNotes.length === 1 ? "" : "s"}`,
  );

  if (currentNotes.length === 0) {
    const empty = document.createElement("li");
    empty.className = "note-list-empty";
    empty.textContent = "No compiled pages yet.";
    list.appendChild(empty);
    emptyHeading.textContent = "Build a source-grounded wiki";
    emptyCopy.textContent =
      "Add a source, review the proposed changes, then read the compiled knowledge here.";
    return;
  }

  emptyHeading.textContent = "Select a wiki page";
  emptyCopy.textContent =
    "Read the durable synthesis, then inspect its supporting claims, sources, and connections without losing context.";

  const notes = [...currentNotes].sort((a, b) =>
    a.title.localeCompare(b.title)
  );
  for (const note of notes) {
    const item = document.createElement("li");
    const button = document.createElement("button");
    button.type = "button";
    button.className = "note-list-button";
    button.dataset.id = String(note.id);
    button.textContent = note.title;
    button.classList.toggle("active", readerState.selectedNoteId === note.id);
    button.addEventListener("click", () => loadNote(note.id, button));
    item.appendChild(button);
    list.appendChild(item);
  }
}

// --- Reader workspace ---

const pageViewButton = document.getElementById("page-view-btn");
const connectionsViewButton = document.getElementById("connections-view-btn");
const readerPanel = document.getElementById("reader-panel");
const readerEmpty = document.getElementById("reader-empty");
const nextAction = document.getElementById("next-action");
const nextActionTitle = document.getElementById("next-action-title");
const nextActionDetail = document.getElementById("next-action-detail");
const nextActionButton = document.getElementById("next-action-button");
const noteContent = document.getElementById("note-content");
const evidencePanel = document.getElementById("evidence-panel");
const evidenceContent = document.getElementById("evidence-content");
const evidenceToggle = document.getElementById("evidence-toggle");
const evidenceClose = document.getElementById("evidence-close");
const graphPanel = document.getElementById("graph-panel");
const graphElement = document.getElementById("graph");
const graphMaximizeButton = document.getElementById("graph-maximize");
const graphFitButton = document.getElementById("graph-fit");
const workspaceTitle = document.getElementById("workspace-title");
const wikiWorkspace = document.getElementById("wiki-workspace");
const reviewWorkspace = document.getElementById("review-workspace");
const wikiNavigationButton = document.getElementById("wiki-nav-btn");
const reviewNavigationButton = document.getElementById("review-open-btn");
const connectionsNavigationButton = document.getElementById(
  "discoveries-open-btn",
);
let readerState = initialReaderState();
let primaryWorkspace = "wiki";

function renderWorkspaceNavigation() {
  const reviewing = primaryWorkspace === "review";
  const connections = !reviewing && readerState.view === "connections";
  for (const [button, active] of [
    [wikiNavigationButton, !reviewing && !connections],
    [reviewNavigationButton, reviewing],
    [connectionsNavigationButton, connections],
  ]) {
    button.classList.toggle("active", active);
    if (active) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
}

function resizeGraphViewport() {
  if (
    graphPanel.classList.contains("hidden") || primaryWorkspace !== "wiki" ||
    graphElement.clientWidth <= 0 || graphElement.clientHeight <= 0
  ) return;
  graphWorkspace.resize();
}

function setGraphMaximized(maximized, resize = true) {
  graphMaximized = Boolean(maximized);
  if (!graphMaximized) graphWorkspace.setAutoFit(false);
  graphPanel.classList.toggle("is-maximized", graphMaximized);
  graphMaximizeButton.setAttribute("aria-pressed", String(graphMaximized));
  graphMaximizeButton.textContent = graphMaximized
    ? "Exit full screen"
    : "Full screen graph";
  renderShell();
  if (graphMaximized) {
    graphPanel.setAttribute("role", "dialog");
    graphPanel.setAttribute("aria-modal", "true");
  } else {
    graphPanel.removeAttribute("role");
    graphPanel.removeAttribute("aria-modal");
  }
  if (resize) requestAnimationFrame(resizeGraphViewport);
}

function renderPrimaryWorkspace() {
  const reviewing = primaryWorkspace === "review";
  wikiWorkspace.classList.toggle("hidden", reviewing);
  reviewWorkspace.classList.toggle("hidden", !reviewing);
  renderWorkspaceNavigation();
  if (reviewing) {
    if (graphMaximized) setGraphMaximized(false);
    graphWorkspace.stop();
  }
}

function setPrimaryWorkspace(workspace, updateHistory = true) {
  primaryWorkspace = workspace === "review" ? "review" : "wiki";
  renderPrimaryWorkspace();
  if (!updateHistory) return;
  const url = new URL(location.href);
  if (primaryWorkspace === "review") url.searchParams.set("view", "review");
  else {
    url.searchParams.delete("view");
    url.searchParams.delete("proposal");
  }
  if (url.href !== location.href) history.pushState({}, "", url);
}

function showWikiWorkspace(updateHistory = true) {
  setPrimaryWorkspace("wiki", updateHistory);
  updateReader({ type: "show-page" });
}

function renderReaderWorkspace() {
  const pageVisible = readerState.view === "page";
  const hasSelection = readerState.selectedNoteId !== null;
  const evidenceVisible = pageVisible && hasSelection &&
    readerState.evidenceOpen;

  if (pageVisible && graphMaximized) setGraphMaximized(false);

  readerPanel.classList.toggle("hidden", !pageVisible);
  graphPanel.classList.toggle("hidden", pageVisible);
  readerEmpty.classList.toggle("hidden", hasSelection);
  noteContent.classList.toggle("hidden", !hasSelection);
  evidencePanel.classList.toggle("hidden", !evidenceVisible);
  evidenceToggle.classList.toggle("hidden", !pageVisible || !hasSelection);
  evidenceToggle.setAttribute("aria-expanded", String(evidenceVisible));
  knowledgeLayout.classList.toggle("evidence-hidden", !evidenceVisible);
  knowledgeLayout.classList.toggle("connections-view", !pageVisible);

  pageViewButton.classList.toggle("active", pageVisible);
  pageViewButton.setAttribute("aria-pressed", String(pageVisible));
  connectionsViewButton.classList.toggle("active", !pageVisible);
  connectionsViewButton.setAttribute("aria-pressed", String(!pageVisible));
  workspaceTitle.textContent = pageVisible ? "Compiled wiki" : "Connections";
  renderWorkspaceNavigation();

  if (pageVisible) graphWorkspace.stop();
  else queueMicrotask(() => graphWorkspace.show());
}

function updateReader(action) {
  readerState = reduceReaderState(readerState, action);
  renderReaderWorkspace();
}

function clearReader(updateHistory = true) {
  updateReader({ type: "clear-note" });
  noteContent.replaceChildren();
  evidenceContent.replaceChildren();
  document.querySelectorAll("#note-list [data-id]").forEach((element) => {
    element.classList.remove("active");
  });
  if (updateHistory) {
    const url = new URL(location.href);
    url.searchParams.delete("note");
    history.replaceState({}, "", url);
  }
}

pageViewButton.addEventListener("click", () => {
  updateReader({ type: "show-page" });
});
connectionsViewButton.addEventListener("click", () => {
  connectionsExplored = true;
  renderNextAction();
  graphWorkspace.setAutoFit(true);
  updateReader({ type: "show-connections" });
  requestAnimationFrame(() =>
    document.getElementById("connections-title").focus({ preventScroll: true })
  );
});
pageListToggle.addEventListener("click", () => {
  updateShell({ type: "toggle-page-list" });
});
graphMaximizeButton.addEventListener("click", () => {
  const maximize = !graphMaximized;
  if (maximize) graphWorkspace.setAutoFit(true);
  setGraphMaximized(maximize);
});
graphFitButton.addEventListener("click", () => {
  graphWorkspace.setAutoFit(false);
  graphWorkspace.fit();
});
evidenceToggle.addEventListener("click", () => {
  updateReader({ type: "toggle-evidence" });
});
evidenceClose.addEventListener("click", () => {
  updateReader({ type: "hide-evidence" });
  evidenceToggle.focus();
});
function renderNextAction() {
  const presentation = nextActionPresentation(
    providerState,
    appliedSourceCount,
    connectionsExplored,
    pendingReviewCount,
  );
  nextAction.classList.toggle("hidden", !presentation);
  if (!presentation) return;
  nextActionTitle.textContent = presentation.title;
  nextActionDetail.textContent = presentation.detail;
  nextActionButton.textContent = presentation.label;
  nextActionButton.dataset.action = presentation.action;
}

async function refreshAppliedSourceCount() {
  try {
    const data = await api("sources");
    appliedSourceCount = (data.sources ?? []).filter((source) =>
      source.pageCount > 0
    ).length;
    renderNextAction();
  } catch {
    // Reading the wiki stays available if source counts cannot be loaded.
  }
}

nextActionButton.addEventListener("click", () => {
  switch (nextActionButton.dataset.action) {
    case "provider":
      void openProviderModal(nextActionButton);
      break;
    case "source":
      addSourceButton.click();
      break;
    case "review":
      void openReviewWorkspace();
      break;
    case "connections":
      connectionsViewButton.click();
      break;
  }
});
wikiNavigationButton.addEventListener("click", () => {
  showWikiWorkspace();
  workspaceTitle.focus({ preventScroll: true });
});

const graphWorkspace = createGraphWorkspace({
  api, getConfig: () => uiConfig,
  isVisible: () => primaryWorkspace === "wiki" && readerState.view === "connections",
  loadNote, getProviderState: () => providerState,
  getPendingDiscoveryCount: () => pendingDiscoveryCount,
  onClearSearch: () => void clearSearch().then(() => searchInput.focus()),
});

function loadGraph() { return graphWorkspace.load(); }
function renderConnectionProposalAction() { graphWorkspace.renderProposalAction(); }

renderReaderWorkspace();
renderPrimaryWorkspace();

// --- Cited wiki query and reviewed write-back ---

const askModal = document.getElementById("ask-modal");
const askInput = document.getElementById("ask-input");
const askSubmit = document.getElementById("ask-submit");
const askSave = document.getElementById("ask-save");
const askStatus = document.getElementById("ask-status");
const askResult = document.getElementById("ask-result");
const askAnswer = document.getElementById("ask-answer");
let reviewedWikiAnswer = null;

function openAskModal() {
  showModalDialog(askModal, askInput);
}

function closeAskModal() {
  closeModalDialog(askModal);
}

function setAskBusy(busy) {
  const modelActions = providerCapabilities(providerState.phase).modelActions;
  askInput.disabled = busy || !modelActions;
  askAnswer.disabled = busy;
  askSubmit.disabled = busy || !modelActions;
  askSave.disabled = busy;
}

function clearReviewedAnswer() {
  reviewedWikiAnswer = null;
  askResult.classList.add("hidden");
  askSave.classList.add("hidden");
  askAnswer.value = "";
  document.getElementById("ask-citations").replaceChildren();
}

function showWikiAnswer(question, data) {
  reviewedWikiAnswer = { question, ...data };
  askAnswer.value = data.answer;
  const citations = document.getElementById("ask-citations");
  citations.replaceChildren();
  for (const citation of data.citations ?? []) {
    const item = document.createElement("li");
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = citation.title;
    button.addEventListener("click", () => loadNote(citation.id));
    item.appendChild(button);
    citations.appendChild(item);
  }
  askResult.classList.remove("hidden");
  askSave.classList.remove("hidden");
}

async function submitWikiQuestion() {
  const question = askInput.value.trim();
  if (!question) return;
  clearReviewedAnswer();
  setAskBusy(true);
  askStatus.textContent = "Reading the compiled wiki...";
  const finishOperation = beginOperation(
    "Reading the compiled wiki with AI…",
    askStatus,
  );
  try {
    const data = await api("query", {
      method: "POST",
      body: JSON.stringify({ question }),
    });
    showWikiAnswer(question, data);
    askStatus.textContent = "Review the answer and citations before saving.";
  } catch (error) {
    askStatus.textContent = error.message;
  } finally {
    finishOperation();
    setAskBusy(false);
  }
}

async function saveReviewedWikiAnswer() {
  if (!reviewedWikiAnswer) return;
  const answer = askAnswer.value.trim();
  if (!answer) {
    askStatus.textContent = "The reviewed synthesis cannot be empty.";
    askAnswer.focus();
    return;
  }
  setAskBusy(true);
  askStatus.textContent = "Saving the reviewed synthesis...";
  const finishOperation = beginOperation(
    "Saving the reviewed synthesis…",
    askStatus,
  );
  try {
    const data = await api("query/save", {
      method: "POST",
      body: JSON.stringify({
        question: reviewedWikiAnswer.question,
        answer,
        citations: reviewedWikiAnswer.citations.map((citation) => citation.id),
        suggestedPage: {
          ...reviewedWikiAnswer.suggestedPage,
          body: answer,
        },
      }),
    });
    askSave.classList.add("hidden");
    const warnings = [...(data.saved.warnings || [])];
    try {
      await Promise.all([loadNoteList(), loadGraph()]);
    } catch (_error) {
      warnings.push("Reload the page to refresh the wiki view");
    }
    askStatus.textContent =
      `Saved “${data.saved.title}”.` +
      (warnings.length ? ` ${warnings.join(". ")}.` : "");
  } catch (error) {
    if (error.code === "PAGE_EXISTS" && error.data?.existingNoteId) {
      askSave.classList.add("hidden");
      askStatus.textContent = "That synthesis page already exists.";
    } else {
      askStatus.textContent = error.message;
    }
  } finally {
    finishOperation();
    setAskBusy(false);
  }
}

document.getElementById("ask-open-btn").addEventListener("click", openAskModal);
document.getElementById("ask-close").addEventListener("click", closeAskModal);
bindModalDismissal(askModal, closeAskModal);
askSubmit.addEventListener("click", submitWikiQuestion);
askSave.addEventListener("click", saveReviewedWikiAnswer);
askInput.addEventListener("keydown", (event) => {
  if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
    event.preventDefault();
    submitWikiQuestion();
  }
});
const proposalReview = createProposalReview({
  api, beginOperation, confirmOperation, consumeSse,
  getProviderState: () => providerState,
  getAppliedSourceCount: () => appliedSourceCount,
  onReviewCountChange(count) { pendingReviewCount = count; renderNextAction(); },
  loadNote, loadNoteList, loadGraph, refreshAppliedSourceCount,
  openSourcesModal, openDiscoveriesModal, setShellQueueCount,
  setPrimaryWorkspace, getPrimaryWorkspace: () => primaryWorkspace,
  showWikiWorkspace,
});

function openReviewWorkspace(...args) { return proposalReview.open(...args); }

const discoveryReview = createDiscoveryReview({
  api, beginOperation, confirmOperation, showModalDialog, closeModalDialog,
  bindModalDismissal, getProviderState: () => providerState,
  getPendingDiscoveryCount: () => pendingDiscoveryCount,
  onDiscoveryCountChange(count) {
    pendingDiscoveryCount = count;
    renderConnectionProposalAction();
  },
  setShellQueueCount, loadGraph, loadNoteList, loadNote,
  openSourcesModal, safeSourceUrl, setPrimaryWorkspace, openProviderModal,
});

function openDiscoveriesModal(...args) { return discoveryReview.open(...args); }

// --- Provider onboarding ---

const providerModeBadge = document.getElementById("provider-mode");
const askOpenButton = document.getElementById("ask-open-btn");
const ingestButton = document.getElementById("ingest-btn");
const sourceProviderHelp = document.getElementById("source-provider-help");
const sourceProviderHelpText = sourceProviderHelp.querySelector("p");
const sourceProviderOpen = document.getElementById("source-provider-open");
let providerState = { phase: "checking", mode: "unknown" };

function renderSearchAvailability() {
  const state = searchAvailabilityPresentation(providerState);
  searchReadiness.dataset.mode = semanticRebuildActive
    ? "checking"
    : state.mode;
  searchReadinessTitle.textContent = state.title;
  searchReadinessDetail.textContent = semanticRebuildActive
    ? `Building the semantic index (${
      providerState.semanticIndex?.embedded ?? 0
    } of ${
      providerState.semanticIndex?.total ?? 0
    } wiki pages). Keyword search remains active until indexing finishes.`
    : state.detail;
  const showAction = semanticRebuildActive || state.actionLabel !== null;
  searchSemanticAction.classList.toggle("hidden", !showAction);
  searchSemanticAction.textContent = semanticRebuildActive
    ? semanticRebuildStopRequested
      ? "Stopping after current batch…"
      : "Stop after current batch"
    : state.actionLabel ?? "Build semantic index";
  searchSemanticAction.disabled = semanticRebuildActive
    ? semanticRebuildStopRequested
    : providerState.phase !== "ready";
}

function renderProviderState(nextState) {
  providerState = { ...providerState, ...nextState };
  const presentation = providerPresentation(providerState);
  const capabilities = providerCapabilities(
    providerState.phase,
    providerState.semanticIndex,
  );
  providerModeBadge.dataset.mode = presentation.badgeMode;
  providerModeBadge.textContent = presentation.text;
  providerModeBadge.title = presentation.description;
  providerModeBadge.setAttribute(
    "aria-label",
    `${presentation.text}. ${presentation.description} Open AI provider settings.`,
  );

  addSourceButton.disabled = false;
  askOpenButton.disabled = !capabilities.modelActions;
  discoveryReview.refreshControls();
  lintAnalyse.disabled = !capabilities.modelActions;
  ingestButton.disabled = !capabilities.modelActions ||
    ingestController.active;
  sourceProviderHelp.classList.toggle("hidden", capabilities.modelActions);
  sourceProviderOpen.textContent = providerState.mode === "remote"
    ? "Check AI provider"
    : "Set up local AI";
  sourceProviderHelpText.textContent = providerState.phase === "checking"
    ? "Checking the selected AI provider. Source preparation will become available when it is ready."
    : capabilities.modelActions
    ? ""
    : nextActionPresentation(providerState, appliedSourceCount, false).detail;
  renderSemanticRebuildButton();
  renderSearchAvailability();
  renderNextAction();
  graphWorkspace.renderProposalAction();
  searchInput.placeholder = capabilities.semanticSearch
    ? "Search wiki pages by meaning..."
    : "Search wiki pages by keyword...";
  const unavailableHelp =
    "AI is unavailable. Reading, evidence, review queues, and keyword search still work.";
  for (
    const control of [
      addSourceButton,
      askOpenButton,
      document.getElementById("discoveries-scan"),
      lintAnalyse,
      ingestButton,
    ]
  ) {
    control.title = capabilities.modelActions ? "" : unavailableHelp;
  }
  proposalReview.refreshControls();
}

sourceProviderOpen.addEventListener("click", () => {
  updateShell({ type: "close-source" });
  openProviderModal(addSourceButton);
});

async function refreshProviderMode() {
  renderProviderState({ phase: "checking", readiness: null });
  let configured;
  try {
    configured = await api("provider");
    renderProviderState({ phase: "configured", mode: configured.mode });
  } catch {
    renderProviderState({ phase: "unavailable", readiness: null });
    return null;
  }
  renderProviderState({ phase: "checking", mode: configured.mode, readiness: null });
  try {
    const data = await api("provider/readiness");
    renderProviderState({
      phase: data.readiness?.ready ? "ready" : "unavailable",
      mode: data.readiness?.mode ?? configured.mode,
      readiness: data.readiness,
      semanticIndex: data.semanticIndex ?? null,
    });
    return { ...configured, readiness: data.readiness };
  } catch {
    renderProviderState({ phase: "unavailable", mode: configured.mode, readiness: null });
    return { ...configured, readiness: null };
  }
}

const providerSettings = createProviderSettings({
  api, beginOperation, showModalDialog, closeModalDialog, bindModalDismissal,
  getProviderState: () => providerState,
  getAppliedSourceCount: () => appliedSourceCount,
  renderProviderState, refreshProviderMode,
});

function openProviderModal(...args) { return providerSettings.open(...args); }
function refreshProviderUsage() { return providerSettings.refreshUsage(); }

// --- Wiki schema ---

const schemaModal = document.getElementById("schema-modal");
const schemaInput = document.getElementById("schema-input");
const schemaSave = document.getElementById("schema-save");
const schemaStatus = document.getElementById("schema-status");

function setSchemaBusy(busy) {
  schemaInput.disabled = busy;
  schemaSave.disabled = busy;
}

async function openSchemaModal() {
  showModalDialog(schemaModal);
  schemaStatus.textContent = "Loading schema...";
  setSchemaBusy(true);
  const finishOperation = beginOperation(
    "Loading the wiki schema…",
    schemaStatus,
  );
  try {
    const data = await api("schema");
    schemaInput.value = data.schema;
    schemaStatus.textContent = "Stored locally as schema.md.";
  } catch (error) {
    schemaStatus.textContent = error.message;
  } finally {
    finishOperation();
    setSchemaBusy(false);
  }
}

function closeSchemaModal() {
  closeModalDialog(schemaModal);
}

async function saveSchema() {
  setSchemaBusy(true);
  schemaSave.textContent = "Saving...";
  schemaStatus.textContent = "Validating schema...";
  const finishOperation = beginOperation(
    "Validating and saving the wiki schema…",
    schemaStatus,
  );
  try {
    const data = await api("schema", {
      method: "PUT",
      body: JSON.stringify({ schema: schemaInput.value }),
    });
    schemaInput.value = data.schema;
    schemaStatus.textContent = "Schema saved and active.";
  } catch (error) {
    schemaStatus.textContent = error.message;
  } finally {
    finishOperation();
    schemaSave.textContent = "Save schema";
    setSchemaBusy(false);
  }
}

document.getElementById("schema-open-btn").addEventListener(
  "click",
  openSchemaModal,
);
document.getElementById("schema-close").addEventListener(
  "click",
  closeSchemaModal,
);
bindModalDismissal(schemaModal, closeSchemaModal);
schemaSave.addEventListener("click", saveSchema);

const sourceBrowser = createSourceBrowser({
  api, beginOperation, showModalDialog, closeModalDialog, bindModalDismissal, loadNote,
});

function openSourcesModal(...args) { return sourceBrowser.open(...args); }

// --- Deterministic wiki health checks ---

const lintModal = document.getElementById("lint-modal");
const lintRefresh = document.getElementById("lint-refresh");
const lintAnalyse = document.getElementById("lint-analyse");
const lintStatus = document.getElementById("lint-status");
const lintSummary = document.getElementById("lint-summary");
const lintIssues = document.getElementById("lint-issues");
const lintAnalysis = document.getElementById("lint-analysis");
const lintAnalysisFindings = document.getElementById(
  "lint-analysis-findings",
);

function closeLintModal() {
  closeModalDialog(lintModal);
}

function lintCount(label, count) {
  const item = document.createElement("span");
  item.className = "lint-count";
  item.textContent = `${count} ${label}`;
  return item;
}

async function runWikiLint() {
  lintRefresh.disabled = true;
  lintAnalyse.disabled = true;
  lintStatus.textContent = "Checking wiki structure and provenance...";
  lintSummary.classList.add("hidden");
  lintIssues.replaceChildren();
  lintAnalysis.classList.add("hidden");
  lintAnalysisFindings.replaceChildren();
  const finishOperation = beginOperation(
    "Checking wiki structure and provenance…",
    lintStatus,
  );
  try {
    const report = await api("lint");
    lintSummary.replaceChildren(
      lintCount("pages", report.pageCount),
      lintCount("sources", report.sourceCount),
      lintCount("errors", report.errorCount),
      lintCount("warnings", report.warningCount),
      lintCount("information", report.infoCount),
    );
    lintSummary.classList.remove("hidden");
    for (const issue of report.issues ?? []) {
      const item = document.createElement("li");
      item.className = "lint-issue";
      item.dataset.severity = issue.severity;
      const pageButton = document.createElement("button");
      pageButton.type = "button";
      pageButton.textContent = issue.pageTitle;
      pageButton.addEventListener("click", () => {
        closeLintModal();
        loadNote(issue.pageId);
      });
      const message = document.createElement("span");
      message.textContent = issue.message;
      item.append(pageButton, message);
      lintIssues.appendChild(item);
    }
    lintStatus.textContent = report.issues?.length
      ? `${report.issues.length} finding(s). Lint made no changes.`
      : "No structural or provenance issues found.";
  } catch (error) {
    lintStatus.textContent = error.message;
  } finally {
    finishOperation();
    lintRefresh.disabled = false;
    lintAnalyse.disabled = !providerCapabilities(providerState.phase)
      .modelActions;
  }
}

async function analyseWikiHealth() {
  lintRefresh.disabled = true;
  lintAnalyse.disabled = true;
  lintStatus.textContent =
    "Analysing contradictions, stale claims, and gaps...";
  const finishOperation = beginOperation(
    "Analysing wiki health with AI…",
    lintStatus,
  );
  try {
    const analysis = await api("lint/analyze", {
      method: "POST",
      body: "{}",
    });
    lintAnalysisFindings.replaceChildren();
    for (const finding of analysis.findings ?? []) {
      const item = document.createElement("li");
      item.className = "lint-analysis-finding";
      item.dataset.severity = finding.severity;
      const summary = document.createElement("div");
      summary.textContent = finding.summary;
      item.appendChild(summary);
      for (const pageId of finding.pageIds ?? []) {
        const page = currentNotes.find((note) => note.id === pageId);
        const button = document.createElement("button");
        button.type = "button";
        button.textContent = page?.title ?? `Wiki page ${pageId}`;
        button.addEventListener("click", () => {
          closeLintModal();
          loadNote(pageId);
        });
        item.appendChild(button);
      }
      const recommendation = document.createElement("span");
      recommendation.className = "lint-recommendation";
      recommendation.textContent = `Next step: ${finding.recommendation}`;
      item.appendChild(recommendation);
      lintAnalysisFindings.appendChild(item);
    }
    lintAnalysis.classList.remove("hidden");
    lintStatus.textContent = analysis.findings?.length
      ? `${analysis.findings.length} cited AI finding(s). No changes were made.`
      : "AI analysis found no supported additional issues.";
  } catch (error) {
    lintStatus.textContent = error.message;
  } finally {
    finishOperation();
    lintRefresh.disabled = false;
    lintAnalyse.disabled = !providerCapabilities(providerState.phase)
      .modelActions;
  }
}

document.getElementById("lint-open-btn").addEventListener("click", () => {
  showModalDialog(lintModal);
  runWikiLint();
});
document.getElementById("lint-close").addEventListener("click", closeLintModal);
bindModalDismissal(lintModal, closeLintModal);
lintRefresh.addEventListener("click", runWikiLint);
lintAnalyse.addEventListener("click", analyseWikiHealth);

function escapeHtml(str) {
  return String(str)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function renderEvidence(page) {
  const summary = page.evidenceSummary;
  const sourceById = new Map(
    (page.sources ?? []).map((source) => [source.id, source]),
  );
  const sourcePositions = new Map(
    (page.sources ?? []).map((source, index) => [source.id, index]),
  );
  const claims = (page.claims ?? []).map((claim) => {
    const text = compactEvidenceText(claim.text);
    const citedSources = (claim.sourceIds ?? []).map((sourceId) =>
      sourceById.get(sourceId)
    ).filter(Boolean);
    const citations = citedSources.length > 0
      ? citedSources.map((source) => {
        const location = evidenceSourceLocation(source);
        const label = evidenceSourceLabel(
          source,
          sourcePositions.get(source.id),
        );
        return `<button type="button" class="note-source-link" ` +
          `data-source-id="${source.id}" title="${escapeHtml(source.title)}" ` +
          `aria-label="${escapeHtml(source.title)}${
            location ? `, ${escapeHtml(location)}` : ""
          }">${escapeHtml(label)}` +
          `${location ? ` · ${escapeHtml(location)}` : ""}</button>`;
      }).join("")
      : "<span>No catalogued source</span>";
    const fullClaim = text.truncated
      ? `<details class="note-claim-full"><summary>Read full claim</summary>` +
        `<p>${escapeHtml(text.fullText)}</p></details>`
      : "";
    return `<li><p>${escapeHtml(text.preview)}</p>` +
      `<div class="note-claim-citations">${citations}</div>` +
      `${fullClaim}</li>`;
  }).join("");
  const sources = (page.sources ?? []).map((source) => {
    const summaryText = String(source.summary ?? "").trim();
    const detail = [
      evidenceActionLabel(source.action),
      evidenceSourceLocation(source),
    ].filter(Boolean).join(" · ");
    const sourceSummary = summaryText
      ? `<details class="note-source-summary"><summary>Source summary</summary>` +
        `<p>${escapeHtml(summaryText)}</p></details>`
      : "";
    return `<li><button type="button" class="note-source-link" ` +
      `data-source-id="${source.id}">${escapeHtml(source.title)}</button>` +
      `<small>${escapeHtml(detail)}</small>` +
      `${sourceSummary}</li>`;
  }).join("");
  const related = (page.related ?? []).map((item) => {
    const relationshipTypes = item.kind === "explicit"
      ? [
        ...new Set((item.relationships ?? []).map((relationship) =>
          String(relationship.type).replaceAll("_", " ")
        )),
      ]
      : [];
    const label = item.kind === "explicit"
      ? `Reviewed wiki link${
        relationshipTypes.length > 0 ? ` · ${relationshipTypes.join(", ")}` : ""
      }`
      : "Mutual semantic proximity";
    return `<li><a href="/?note=${encodeURIComponent(item.id)}" ` +
      `data-id="${item.id}" class="related-link">${
        escapeHtml(item.title)
      }</a><small>${escapeHtml(label)}</small></li>`;
  }).join("");

  evidenceContent.innerHTML = `
    <div class="evidence-summary" aria-label="Evidence summary">
      <span><strong>${summary.sourceCount}</strong> sources</span>
      <span><strong>${summary.claimCount}</strong> cited claims</span>
      <span><strong>${summary.explicitLinkCount}</strong> reviewed links</span>
    </div>
    <section class="evidence-section">
      <h3>Claim evidence</h3>
      ${
    claims
      ? `<ol class="note-claim-list">${claims}</ol>`
      : '<p class="evidence-empty">No claim-level citations recorded.</p>'
  }
    </section>
    <section class="evidence-section">
      <h3>Sources</h3>
      ${
    sources
      ? `<ul class="note-sources">${sources}</ul>`
      : '<p class="evidence-empty">No source provenance recorded.</p>'
  }
    </section>
    <section class="evidence-section">
      <h3>Related pages</h3>
      ${
    related
      ? `<ul class="related-pages">${related}</ul>`
      : '<p class="evidence-empty">No related pages yet.</p>'
  }
    </section>`;

  evidenceContent.querySelectorAll(".note-source-link").forEach((element) => {
    element.addEventListener("click", async () => {
      await openSourcesModal(Number(element.dataset.sourceId));
    });
  });
  evidenceContent.querySelectorAll(".related-link").forEach((element) => {
    element.addEventListener("click", (event) => {
      if (
        event.button !== 0 || event.metaKey || event.ctrlKey ||
        event.shiftKey || event.altKey
      ) return;
      event.preventDefault();
      loadNote(Number(element.dataset.id));
    });
  });
}

async function loadNote(id, listButton, updateHistory = true) {
  const data = await api(`notes/${encodeURIComponent(id)}`);
  setPrimaryWorkspace("wiki", false);
  if (updateHistory) {
    const url = new URL(location.href);
    url.searchParams.delete("view");
    url.searchParams.delete("proposal");
    if (url.searchParams.get("note") !== String(id)) {
      url.searchParams.set("note", String(id));
      history.pushState({}, "", url);
    } else if (url.href !== location.href) {
      history.pushState({}, "", url);
    }
  }
  document.querySelectorAll("#note-list [data-id]").forEach((element) => {
    element.classList.remove("active");
  });
  const activeItem = listButton ?? document.querySelector(
    `#note-list [data-id="${CSS.escape(String(id))}"]`,
  );
  activeItem?.classList.add("active");

  noteContent.innerHTML = `
    <header class="reader-page-header">
      <p class="reader-page-state">Compiled wiki page</p>
      <h1>${escapeHtml(data.title)}</h1>
      <p>${data.sources?.length ?? 0} supporting source${
    data.sources?.length === 1 ? "" : "s"
  } · ${data.claims?.length ?? 0} cited claim${
    data.claims?.length === 1 ? "" : "s"
  }</p>
    </header>
    <div class="note-body">${data.bodyHtml}</div>`;
  renderEvidence(data);
  updateReader({ type: "select-note", noteId: Number(id) });
  noteContent.focus({ preventScroll: true });
}

// --- Search ---

const searchInput = document.getElementById("search-input");

async function clearSearch() {
  searchInput.value = "";
  await Promise.all([graphWorkspace.clearSearch().catch(() => {}), loadNoteList()]);
}

searchInput.addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    const q = e.target.value.trim();
    if (q.length < 2) return;
    doSearch(q);
  }
  if (e.key === "Escape") {
    if (!graphMaximized) void clearSearch();
  }
});
searchInput.addEventListener("input", () => {
  if (!searchInput.value.trim() && graphWorkspace.hasSearch) {
    void clearSearch();
  }
});
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && graphMaximized) {
    event.preventDefault();
    setGraphMaximized(false);
    graphMaximizeButton.focus();
    return;
  }
  if (
    event.key === "Escape" && event.target !== searchInput &&
    graphWorkspace.hasFocus
  ) {
    graphWorkspace.clearFocus();
  }
});

async function doSearch(q, requestedMode) {
  setPrimaryWorkspace("wiki");
  const list = document.getElementById("note-list");
  const pageCount = document.getElementById("page-count");

  list.innerHTML = '<li class="search-progress">Searching…</li>';
  searchInput.disabled = true;
  void graphWorkspace.clearSearch(false);
  let attemptedMode = requestedMode ?? "keyword";

  try {
    await refreshProviderMode();
    const searchMode = requestedMode ?? providerCapabilities(
      providerState.phase,
      providerState.semanticIndex,
    ).searchMode;
    attemptedMode = searchMode;
    document.getElementById("note-list-heading").textContent = "Search results";
    const searchMethod = document.getElementById("search-method");
    searchMethod.textContent = searchMethodSummary(searchMode);
    searchMethod.classList.remove("hidden");
    const data = await api(
      `search?q=${encodeURIComponent(q)}&mode=${searchMode}`,
    );
    const results = data.results ?? [];
    await graphWorkspace.search(q, results.map((result) => result.id)).catch(() => {});
    pageCount.textContent = String(results.length);
    pageCount.setAttribute(
      "aria-label",
      `${results.length} search result${results.length === 1 ? "" : "s"}`,
    );
    list.innerHTML = "";
    for (const [resultIndex, result] of results.entries()) {
      const li = document.createElement("li");
      const button = document.createElement("button");
      button.type = "button";
      button.className = "note-list-button search-result";
      const title = document.createElement("span");
      title.className = "search-result-title";
      title.textContent = result.title;
      button.appendChild(title);
      const metric = searchResultMetric(result, resultIndex + 1);
      if (metric) {
        const relevance = document.createElement("span");
        relevance.className = "search-result-relevance";
        relevance.textContent = metric.text;
        relevance.title = metric.explanation;
        relevance.setAttribute(
          "aria-label",
          `${metric.text}. ${metric.explanation}`,
        );
        button.appendChild(relevance);
      }
      button.dataset.id = String(result.id);
      button.addEventListener("click", () => loadNote(result.id, button));
      li.appendChild(button);
      list.appendChild(li);
    }
    if (list.children.length === 0) {
      list.innerHTML = '<li class="search-empty">No results</li>';
    }
  } catch (err) {
    await graphWorkspace.clearSearch().catch(() => {});
    list.replaceChildren();
    const item = document.createElement("li");
    item.className = "search-error";
    const message = document.createElement("span");
    message.textContent = `Search error: ${err.message}`;
    item.appendChild(message);
    if (attemptedMode !== "keyword") {
      const retry = document.createElement("button");
      retry.type = "button";
      retry.textContent = "Retry with keyword search";
      retry.addEventListener("click", () => doSearch(q, "keyword"));
      item.appendChild(retry);
    }
    list.appendChild(item);
  } finally {
    searchInput.disabled = false;
  }
}

const ingestController = createIngestController({
  beginOperation, consumeSse, getConfig: () => uiConfig,
  isSourceOpen: () => shellState.sourceOpen,
  getProviderState: () => providerState,
  updateShell, openReviewWorkspace, loadNoteList, loadGraph, refreshShellCounts,
});

// --- Init ---

await fetchConfig();
void Promise.all([refreshProviderMode(), refreshProviderUsage()]);
await refreshShellCounts();
const [initialNotes] = await Promise.allSettled([
  loadNoteList(),
  loadGraph(),
]);
if (initialNotes.status === "rejected") {
  const item = document.createElement("li");
  item.className = "note-list-error";
  item.textContent =
    "Wiki pages are temporarily unavailable. Refresh to retry.";
  document.getElementById("note-list").replaceChildren(item);
}
async function restoreLocationState(initial = false) {
  const params = new URLSearchParams(location.search);
  if (params.get("view") === "review") {
    const proposalId = Number(params.get("proposal"));
    await openReviewWorkspace(
      Number.isSafeInteger(proposalId) && proposalId > 0
        ? proposalId
        : undefined,
      false,
    );
    return;
  }

  setPrimaryWorkspace("wiki", false);
  const noteId = Number(params.get("note"));
  if (Number.isSafeInteger(noteId) && noteId > 0) {
    await loadNote(noteId, undefined, false);
    return;
  }
  if (
    initial && initialNotes.status === "fulfilled" && currentNotes.length > 0
  ) {
    const firstNote = [...currentNotes].sort((a, b) =>
      a.title.localeCompare(b.title)
    )[0];
    const url = new URL(location.href);
    url.searchParams.set("note", String(firstNote.id));
    history.replaceState({}, "", url);
    await loadNote(firstNote.id, undefined, false);
  } else clearReader(false);
}

await restoreLocationState(true);
globalThis.addEventListener("popstate", () => {
  restoreLocationState().catch((error) => {
    console.error("Could not restore workspace", error);
  });
});
new ResizeObserver(() => {
  if (readerState.view === "connections") {
    resizeGraphViewport();
  }
}).observe(graphElement);
