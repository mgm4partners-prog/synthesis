import { providerCapabilities } from "./provider_readiness.js";
import { discoveryBatchConfirmation, discoveryCoverageSummary,
  MAX_DISCOVERY_BATCH_ITEMS } from "./review_workflow.js";

export function createDiscoveryReview({
  api, beginOperation, confirmOperation, showModalDialog, closeModalDialog,
  bindModalDismissal, getProviderState, getPendingDiscoveryCount,
  onDiscoveryCountChange, setShellQueueCount, loadGraph, loadNoteList,
  loadNote, openSourcesModal, safeSourceUrl, setPrimaryWorkspace, openProviderModal,
}) {
  const connectionsNavigationButton = document.getElementById("discoveries-open-btn");
  const connectionsViewButton = document.getElementById("connections-view-btn");

  // --- Reviewed discoveries ---

  const discoveriesModal = document.getElementById("discoveries-modal");
  const discoveriesStatus = document.getElementById("discoveries-status");
  const discoveriesList = document.getElementById("discoveries-list");
  const discoveryPagination = document.getElementById("discovery-pagination");
  const discoveryPreviousPage = document.getElementById("discovery-previous-page");
  const discoveryNextPage = document.getElementById("discovery-next-page");
  const discoveryPagePosition = document.getElementById("discovery-page-position");
  const discoveryDetail = document.getElementById("discovery-detail");
  const discoveryInvestigate = document.getElementById(
    "discovery-investigate",
  );
  const discoveryReject = document.getElementById("discovery-reject");
  const discoveryConfirm = document.getElementById("discovery-confirm");
  const discoveriesScan = document.getElementById("discoveries-scan");
  const discoveryDetailTitle = document.getElementById(
    "discovery-detail-title",
  );
  const discoveryActionNote = document.getElementById("discovery-action-note");
  const discoveryFilterText = document.getElementById("discovery-filter-text");
  const discoveryFilterType = document.getElementById("discovery-filter-type");
  const discoverySelectFiltered = document.getElementById(
    "discovery-select-filtered",
  );
  const discoveryClearSelection = document.getElementById(
    "discovery-clear-selection",
  );
  const discoverySelectionCount = document.getElementById(
    "discovery-selection-count",
  );
  const discoveryBatchReject = document.getElementById(
    "discovery-batch-reject",
  );
  const discoveryBatchConfirm = document.getElementById(
    "discovery-batch-confirm",
  );
  const discoveryBatchConfirmationPanel = document.getElementById(
    "discovery-batch-confirmation",
  );
  const discoveryBatchWarning = document.getElementById(
    "discovery-batch-warning",
  );
  const discoveryBatchConfirmationPhrase = document.getElementById(
    "discovery-batch-confirmation-phrase",
  );
  const discoveryBatchConfirmationInput = document.getElementById(
    "discovery-batch-confirmation-input",
  );
  const discoveryBatchCancel = document.getElementById(
    "discovery-batch-cancel",
  );
  const discoveryBatchApply = document.getElementById("discovery-batch-apply");
  let selectedDiscoveryId = null;
  let selectedDiscoveryStatus = null;
  let openDiscoveries = [];
  let filteredDiscoveries = [];
  let discoveryPageOffset = 0;
  let discoveryPageTotal = 0;
  const discoveryPageSize = 50;
  let discoveryLoadSequence = 0;
  let discoveryFilterTimer = null;
  let discoveryBusy = false;
  let discoveryBatchSnapshot = null;
  const selectedDiscoveryIds = new Set();
  let discoverySweepRunning = false;
  let discoverySweepStopRequested = false;

  function discoveryKindLabel(discovery) {
    return discovery.proposalKind === "consolidation"
      ? "Consolidation candidate"
      : discovery.relationshipType.replaceAll("_", " ");
  }

  function updateDiscoveryControls() {
    const selectionCount = selectedDiscoveryIds.size;
    discoveriesScan.disabled = !providerCapabilities(getProviderState().phase)
      .modelActions ||
      (discoveryBusy && !discoverySweepRunning) || discoverySweepStopRequested;
    discoveriesScan.textContent = discoverySweepRunning
      ? "Pause after current batch"
      : "Compare all sources";
    discoveryInvestigate.disabled = discoveryBusy || !selectedDiscoveryId ||
      selectedDiscoveryStatus === "investigating";
    discoveryReject.disabled = discoveryBusy || !selectedDiscoveryId;
    discoveryConfirm.disabled = discoveryBusy || !selectedDiscoveryId;
    discoveryFilterText.disabled = discoveryBusy;
    discoveryFilterType.disabled = discoveryBusy;
    discoveryBatchConfirmationInput.disabled = discoveryBusy;
    discoveryBatchCancel.disabled = discoveryBusy;
    discoverySelectFiltered.disabled = discoveryBusy ||
      filteredDiscoveries.length === 0;
    discoveryPreviousPage.disabled = discoveryBusy || discoveryPageOffset === 0;
    discoveryNextPage.disabled = discoveryBusy ||
      discoveryPageOffset + discoveryPageSize >= discoveryPageTotal ||
      discoveryPageOffset + discoveryPageSize > 100_000;
    discoveryClearSelection.disabled = discoveryBusy || selectionCount === 0;
    discoveryBatchReject.disabled = discoveryBusy || selectionCount === 0;
    discoveryBatchConfirm.disabled = discoveryBusy || selectionCount === 0;
    discoverySelectionCount.textContent = `${selectionCount} selected`;
    for (
      const control of discoveriesList.querySelectorAll(
        ".discovery-select-checkbox, .discovery-list-button",
      )
    ) control.disabled = discoveryBusy;
    const expected = discoveryBatchSnapshot?.phrase ?? "";
    discoveryBatchApply.disabled = discoveryBusy || !expected ||
      discoveryBatchConfirmationInput.value !== expected;
  }

  function setDiscoveryBusy(busy) {
    discoveryBusy = busy;
    updateDiscoveryControls();
  }

  function closeDiscoveryBatchConfirmation() {
    discoveryBatchSnapshot = null;
    discoveryBatchConfirmationInput.value = "";
    discoveryBatchConfirmationPanel.classList.add("hidden");
    updateDiscoveryControls();
  }

  function changeDiscoverySelection(id, selected) {
    closeDiscoveryBatchConfirmation();
    if (selected) {
      if (selectedDiscoveryIds.size >= MAX_DISCOVERY_BATCH_ITEMS) {
        discoveriesStatus.textContent =
          `A batch can contain at most ${MAX_DISCOVERY_BATCH_ITEMS} proposals. Narrow the filter or review this selection first.`;
        return false;
      }
      selectedDiscoveryIds.add(id);
    } else {
      selectedDiscoveryIds.delete(id);
    }
    updateDiscoveryControls();
    return true;
  }

  function closeDiscoveriesModal() {
    closeModalDialog(discoveriesModal);
    selectedDiscoveryId = null;
    selectedDiscoveryStatus = null;
    closeDiscoveryBatchConfirmation();
  }

  function discoveryPageButton(page) {
    const item = document.createElement("li");
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = page.title;
    button.addEventListener("click", () => {
      closeDiscoveriesModal();
      loadNote(page.id);
    });
    item.appendChild(button);
    return item;
  }

  function discoverySourceItem(source) {
    const item = document.createElement("li");
    const local = document.createElement("button");
    local.type = "button";
    local.textContent = `Read archived source: ${source.title}`;
    local.addEventListener("click", () => void openSourcesModal(source.id));
    item.appendChild(local);
    const sourceUrl = safeSourceUrl(source.sourceUrl);
    if (sourceUrl) {
      const link = document.createElement("a");
      link.href = sourceUrl;
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      link.textContent = "Open original online";
      item.appendChild(link);
    }
    return item;
  }

  function showDiscovery(discovery) {
    selectedDiscoveryId = discovery.id;
    selectedDiscoveryStatus = discovery.status;
    document.getElementById("discovery-relationship").textContent =
      discoveryKindLabel(discovery);
    document.getElementById("discovery-review-state").textContent =
      discovery.status === "investigating"
        ? "Marked for investigation · still a proposal"
        : "Awaiting your review · no wiki link yet";
    document.getElementById("discovery-explanation").textContent = discovery
      .explanation;
    document.getElementById("discovery-significance").textContent = discovery
      .significance;
    document.getElementById("discovery-confidence").textContent =
      `Model confidence: ${
        Math.round(discovery.confidence * 100)
      }% · ${discovery.productionMethod} · ${discovery.model}. This is a model self-rating, not factual certainty.`;
    document.getElementById("discovery-pages").replaceChildren(
      ...discovery.pages.map(discoveryPageButton),
    );
    document.getElementById("discovery-sources").replaceChildren(
      ...discovery.sources.map(discoverySourceItem),
    );
    const isConsolidation = discovery.proposalKind === "consolidation";
    discoveryDetailTitle.textContent = isConsolidation
      ? "Possible consolidation"
      : "Potential relationship";
    discoveryConfirm.textContent = isConsolidation
      ? "Confirm overlap link"
      : "Confirm link";
    discoveryActionNote.textContent = isConsolidation
      ? "Confirmation records the reviewed overlap as a typed relationship and explicit link. It does not merge or delete either page."
      : "Confirmation records this typed reviewed relationship and an ordinary explicit wiki link.";
    discoveryDetail.classList.remove("hidden");
    updateDiscoveryControls();
  }

  async function loadDiscoveryDetail(discoveryId, button) {
    selectedDiscoveryId = discoveryId;
    selectedDiscoveryStatus = null;
    for (const item of discoveriesList.querySelectorAll("button")) {
      item.classList.toggle("active", item === button);
    }
    discoveriesStatus.textContent = "Loading discovery evidence...";
    discoveryDetail.classList.add("hidden");
    const finishOperation = beginOperation(
      "Loading discovery evidence…",
      discoveriesStatus,
    );
    try {
      const data = await api(`discoveries/${discoveryId}`);
      if (selectedDiscoveryId !== discoveryId) return;
      showDiscovery(data.discovery);
      discoveriesStatus.textContent =
        "Review the cited pages and sources before acting.";
    } catch (error) {
      if (selectedDiscoveryId !== discoveryId) return;
      discoveriesStatus.textContent = error.message;
    } finally {
      finishOperation();
    }
  }

  function refreshDiscoveryTypeFilter(types) {
    const current = discoveryFilterType.value;
    const options = [
      Object.assign(document.createElement("option"), {
        value: "all",
        textContent: "All relationships",
      }),
      ...types
        .sort()
        .map((relationshipType) =>
          Object.assign(document.createElement("option"), {
            value: relationshipType,
            textContent: relationshipType.replaceAll("_", " "),
          })
        ),
    ];
    discoveryFilterType.replaceChildren(...options);
    if (options.some((option) => option.value === current)) {
      discoveryFilterType.value = current;
    }
  }

  function renderDiscoveryList(preferredId) {
    filteredDiscoveries = openDiscoveries;
    discoveriesList.replaceChildren();
    for (const discovery of filteredDiscoveries) {
      const item = document.createElement("li");
      item.className = "discovery-list-row";
      const checkbox = document.createElement("input");
      checkbox.type = "checkbox";
      checkbox.className = "discovery-select-checkbox";
      checkbox.checked = selectedDiscoveryIds.has(discovery.id);
      checkbox.setAttribute(
        "aria-label",
        `Select ${discovery.pages.map((page) => page.title).join(" and ")}`,
      );
      checkbox.addEventListener("change", () => {
        if (!changeDiscoverySelection(discovery.id, checkbox.checked)) {
          checkbox.checked = false;
        }
      });
      const button = document.createElement("button");
      button.type = "button";
      button.className = "discovery-list-button";
      const relationship = document.createElement("span");
      relationship.textContent = discoveryKindLabel(discovery);
      const pages = document.createElement("small");
      pages.textContent = discovery.pages.map((page) => page.title).join(" ↔ ");
      button.append(relationship, pages);
      button.addEventListener(
        "click",
        () => loadDiscoveryDetail(discovery.id, button),
      );
      if (discovery.id === preferredId) button.dataset.preferred = "true";
      if (discovery.id === selectedDiscoveryId) button.classList.add("active");
      item.append(checkbox, button);
      discoveriesList.appendChild(item);
    }
    discoveryPagination.classList.toggle("hidden", discoveryPageTotal <= discoveryPageSize);
    discoveryPagePosition.textContent = discoveryPageTotal === 0 ? "No proposals" :
      `${discoveryPageOffset + 1}–${Math.min(discoveryPageOffset + discoveryPageSize, discoveryPageTotal)} of ${discoveryPageTotal}`;
    if (filteredDiscoveries.length === 0) {
      selectedDiscoveryId = null;
      selectedDiscoveryStatus = null;
      discoveryDetail.classList.add("hidden");
      discoveriesStatus.textContent = getPendingDiscoveryCount() === 0
        ? "No open synthesis proposals. Compare all sources after adding evidence."
        : "No synthesis proposals match the current filter.";
      updateDiscoveryControls();
      return;
    }
    const selectedIsVisible = filteredDiscoveries.some((discovery) =>
      discovery.id === selectedDiscoveryId
    );
    if (!selectedIsVisible) {
      selectedDiscoveryId = null;
      selectedDiscoveryStatus = null;
      discoveryDetail.classList.add("hidden");
      const preferred = discoveriesList.querySelector(
        '[data-preferred="true"]',
      );
      (preferred ?? discoveriesList.querySelector(".discovery-list-button"))
        ?.click();
    }
    updateDiscoveryControls();
  }

  async function loadDiscoveries(preferredId, refreshCount = false) {
    const sequence = ++discoveryLoadSequence;
    discoveriesStatus.textContent = "Loading open synthesis proposals...";
    const params = new URLSearchParams({
      limit: String(discoveryPageSize),
      offset: String(discoveryPageOffset),
    });
    if (discoveryFilterText.value.trim()) {
      params.set("q", discoveryFilterText.value.trim());
    }
    if (discoveryFilterType.value !== "all") {
      params.set("type", discoveryFilterType.value);
    }
    const unfiltered = !params.has("q") && !params.has("type");
    const [summary, data] = await Promise.all([
      refreshCount && !unfiltered
        ? api("discoveries?limit=1")
        : Promise.resolve(null),
      api(`discoveries?${params}`),
    ]);
    if (sequence !== discoveryLoadSequence) return;
    openDiscoveries = data.discoveries ?? [];
    discoveryPageTotal = data.total ?? 0;
    if (refreshCount) {
      onDiscoveryCountChange(summary?.total ?? discoveryPageTotal);
      setShellQueueCount(
        "discoveries-count",
        getPendingDiscoveryCount(),
        "open synthesis proposal",
        "open synthesis proposals",
      );
    }
    if (discoveryPageOffset >= discoveryPageTotal && discoveryPageOffset > 0) {
      discoveryPageOffset = Math.max(0, Math.ceil(discoveryPageTotal / discoveryPageSize) - 1) * discoveryPageSize;
      return loadDiscoveries(preferredId, false);
    }
    refreshDiscoveryTypeFilter(data.types ?? []);
    renderDiscoveryList(preferredId);
  }

  async function openDiscoveriesModal(preferredId) {
    showModalDialog(discoveriesModal);
    const finishOperation = beginOperation(
      "Loading synthesis proposals…",
      discoveriesStatus,
    );
    try {
      await loadDiscoveries(preferredId, true);
    } catch (error) {
      discoveriesStatus.textContent = error.message;
    } finally {
      finishOperation();
    }
  }

  async function scanDiscoveries() {
    if (discoverySweepRunning) {
      discoverySweepStopRequested = true;
      discoveriesScan.disabled = true;
      discoveriesStatus.textContent = "Pausing after the current batch...";
      return;
    }
    discoverySweepRunning = true;
    discoverySweepStopRequested = false;
    setDiscoveryBusy(true);
    discoveriesStatus.textContent =
      "Building the cross-source candidate frontier...";
    const finishOperation = beginOperation(
      "Comparing sources with AI…",
      discoveriesStatus,
    );
    let generation;
    let preferredId;
    let lastCoverage;
    try {
      while (true) {
        const data = await api("discoveries/generate", {
          method: "POST",
          body: JSON.stringify(generation === undefined ? {} : { generation }),
        });
        generation = data.coverage?.generation ?? undefined;
        preferredId ??= data.discoveries?.[0]?.id;
        lastCoverage = data.coverage;
        discoveriesStatus.textContent = discoveryCoverageSummary(lastCoverage);
        if (lastCoverage?.complete || discoverySweepStopRequested) break;
      }
      await loadDiscoveries(preferredId, true);
      discoveriesStatus.textContent = discoverySweepStopRequested
        ? `Sweep paused. ${discoveryCoverageSummary(lastCoverage)}`
        : discoveryCoverageSummary(lastCoverage);
    } catch (error) {
      discoveriesStatus.textContent = error.message;
    } finally {
      finishOperation();
      discoverySweepRunning = false;
      discoverySweepStopRequested = false;
      setDiscoveryBusy(false);
    }
  }

  function selectFilteredDiscoveries() {
    closeDiscoveryBatchConfirmation();
    let added = 0;
    for (const discovery of filteredDiscoveries) {
      if (selectedDiscoveryIds.has(discovery.id)) continue;
      if (selectedDiscoveryIds.size >= MAX_DISCOVERY_BATCH_ITEMS) break;
      selectedDiscoveryIds.add(discovery.id);
      added++;
    }
    renderDiscoveryList(selectedDiscoveryId);
    if (selectedDiscoveryIds.size >= MAX_DISCOVERY_BATCH_ITEMS) {
      discoveriesStatus.textContent =
        `Selected ${MAX_DISCOVERY_BATCH_ITEMS} proposals, the maximum per batch. Review this batch or narrow the filter.`;
    } else {
      discoveriesStatus.textContent = `${added} proposal${
        added === 1 ? "" : "s"
      } added from this page to the selection.`;
    }
  }

  function beginDiscoveryBatch(action) {
    if (selectedDiscoveryIds.size === 0) return;
    const ids = [...selectedDiscoveryIds].sort((left, right) => left - right);
    const phrase = discoveryBatchConfirmation(action, ids.length);
    discoveryBatchSnapshot = { action, ids, phrase };
    discoveryBatchConfirmationPhrase.textContent = phrase;
    discoveryBatchWarning.textContent = action === "confirm"
      ? `This records ${ids.length} model-proposed relationships as portable typed metadata and explicit wiki links. Every evidence page must still match the version reviewed by the model.`
      : `This rejects ${ids.length} selected proposals. No wiki links will be added.`;
    discoveryBatchConfirmationInput.value = "";
    discoveryBatchConfirmationPanel.classList.remove("hidden");
    discoveryBatchConfirmationInput.focus();
    updateDiscoveryControls();
  }

  async function applyDiscoveryBatch() {
    const snapshot = discoveryBatchSnapshot;
    if (
      !snapshot ||
      discoveryBatchConfirmationInput.value !== snapshot.phrase
    ) return;
    setDiscoveryBusy(true);
    discoveriesStatus.textContent = snapshot.action === "confirm"
      ? `Confirming ${snapshot.ids.length} selected relationships...`
      : `Rejecting ${snapshot.ids.length} selected proposals...`;
    const finishOperation = beginOperation(
      snapshot.action === "confirm"
        ? "Confirming selected relationships…"
        : "Rejecting selected proposals…",
      discoveriesStatus,
    );
    try {
      const result = await api("discoveries/batch", {
        method: "POST",
        body: JSON.stringify({
          action: snapshot.action,
          ids: snapshot.ids,
          confirm: snapshot.phrase,
        }),
      });
      for (const id of snapshot.ids) selectedDiscoveryIds.delete(id);
      closeDiscoveryBatchConfirmation();
      const warnings = [...(result.warnings || [])];
      try {
        if (snapshot.action === "confirm") await loadGraph();
        await loadDiscoveries(undefined, true);
      } catch (_error) {
        warnings.push("Reload the page to refresh the proposal list and graph");
      }
      const summary = snapshot.action === "confirm"
        ? `Confirmed ${result.reviewed.length} proposals and added ${result.linksAdded} typed reviewed links.`
        : `Rejected ${result.reviewed.length} proposals. No wiki links were added.`;
      discoveriesStatus.textContent = summary +
        (warnings.length ? ` ${warnings.join(". ")}.` : "");
    } catch (error) {
      discoveriesStatus.textContent = error.message;
    } finally {
      finishOperation();
      setDiscoveryBusy(false);
    }
  }

  async function reviewSelectedDiscovery(action) {
    if (!selectedDiscoveryId) return;
    setDiscoveryBusy(true);
    discoveriesStatus.textContent = `${action} discovery...`;
    const actionLabel = {
      investigate: "Marking the discovery for investigation…",
      reject: "Rejecting the discovery…",
      confirm: "Confirming the discovery link…",
    }[action];
    const finishOperation = beginOperation(actionLabel, discoveriesStatus);
    try {
      const data = await api(`discoveries/${selectedDiscoveryId}/${action}`, {
        method: "POST",
        body: "{}",
      });
      if (action === "investigate") {
        showDiscovery(data.discovery);
        discoveriesStatus.textContent = "Marked for investigation.";
        return;
      }
      selectedDiscoveryIds.delete(selectedDiscoveryId);
      const warnings = [...(data.warnings || [])];
      try {
        if (action === "confirm") await loadGraph();
        await loadDiscoveries(undefined, true);
      } catch (_error) {
        warnings.push("Reload the page to refresh the proposal list and graph");
      }
      discoveriesStatus.textContent =
        (action === "confirm" ? "Confirmed the reviewed link." : "Rejected the proposal.") +
        (warnings.length ? ` ${warnings.join(". ")}.` : "");
    } catch (error) {
      discoveriesStatus.textContent = error.message;
    } finally {
      finishOperation();
      setDiscoveryBusy(false);
      if (action === "investigate") discoveryInvestigate.disabled = true;
    }
  }

  discoveryFilterText.addEventListener("input", () => {
    clearTimeout(discoveryFilterTimer);
    discoveryPageOffset = 0;
    discoveryFilterTimer = setTimeout(() => {
      void loadDiscoveries().catch((error) => {
        discoveriesStatus.textContent = error.message;
      });
    }, 220);
  });
  discoveryFilterType.addEventListener("change", () => {
    discoveryPageOffset = 0;
    void loadDiscoveries().catch((error) => {
      discoveriesStatus.textContent = error.message;
    });
  });
  discoveryPreviousPage.addEventListener("click", () => {
    discoveryPageOffset = Math.max(0, discoveryPageOffset - discoveryPageSize);
    void loadDiscoveries().catch((error) => {
      discoveriesStatus.textContent = error.message;
    });
  });
  discoveryNextPage.addEventListener("click", () => {
    discoveryPageOffset += discoveryPageSize;
    void loadDiscoveries().catch((error) => {
      discoveriesStatus.textContent = error.message;
    });
  });
  discoverySelectFiltered.addEventListener("click", selectFilteredDiscoveries);
  discoveryClearSelection.addEventListener("click", () => {
    selectedDiscoveryIds.clear();
    closeDiscoveryBatchConfirmation();
    renderDiscoveryList(selectedDiscoveryId);
    discoveriesStatus.textContent = "Selection cleared.";
  });
  discoveryBatchReject.addEventListener(
    "click",
    () => beginDiscoveryBatch("reject"),
  );
  discoveryBatchConfirm.addEventListener(
    "click",
    () => beginDiscoveryBatch("confirm"),
  );
  discoveryBatchConfirmationInput.addEventListener(
    "input",
    updateDiscoveryControls,
  );
  discoveryBatchCancel.addEventListener("click", closeDiscoveryBatchConfirmation);
  discoveryBatchApply.addEventListener("click", applyDiscoveryBatch);
  connectionsNavigationButton.addEventListener("click", () => {
    setPrimaryWorkspace("wiki");
    connectionsViewButton.click();
  });
  document.getElementById("connection-proposals-open").addEventListener(
    "click",
    async () => {
      if (getPendingDiscoveryCount() > 0 ||
        providerCapabilities(getProviderState().phase).modelActions) {
        await openDiscoveriesModal();
        if (getPendingDiscoveryCount() === 0 &&
          providerCapabilities(getProviderState().phase).modelActions) {
          await scanDiscoveries();
        }
      } else {
        void openProviderModal(document.getElementById("connection-proposals-open"));
      }
    },
  );
  document.getElementById("discoveries-close").addEventListener(
    "click",
    closeDiscoveriesModal,
  );
  bindModalDismissal(discoveriesModal, closeDiscoveriesModal);
  discoveriesScan.addEventListener("click", scanDiscoveries);
  discoveryInvestigate.addEventListener(
    "click",
    () => reviewSelectedDiscovery("investigate"),
  );
  discoveryReject.addEventListener(
    "click",
    () => reviewSelectedDiscovery("reject"),
  );
  discoveryConfirm.addEventListener(
    "click",
    () => reviewSelectedDiscovery("confirm"),
  );
  return { open: openDiscoveriesModal, refreshControls: updateDiscoveryControls };
}
