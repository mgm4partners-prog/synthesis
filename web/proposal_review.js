import { providerCapabilities } from "./provider_readiness.js";
import { REVIEW_DECISIONS, reviewDecisionsForEveryChange,
  reviewDecisionSummary } from "./review_workflow.js";

export function createProposalReview({
  api, beginOperation, confirmOperation, consumeSse,
  getProviderState, getAppliedSourceCount, onReviewCountChange,
  loadNote, loadNoteList, loadGraph, refreshAppliedSourceCount,
  openSourcesModal, openDiscoveriesModal, setShellQueueCount,
  setPrimaryWorkspace, getPrimaryWorkspace, showWikiWorkspace,
}) {
  const reviewNavigationButton = document.getElementById("review-open-btn");
  const addSourceButton = document.getElementById("add-source-btn");
  const connectionsViewButton = document.getElementById("connections-view-btn");
  // --- Ingest proposal review ---

  const reviewStatus = document.getElementById("review-status");
  const proposalList = document.getElementById("proposal-list");
  const proposalDetail = document.getElementById("proposal-detail");
  const proposalChanges = document.getElementById("proposal-changes");
  const proposalApprove = document.getElementById("proposal-approve");
  const proposalIncludeAll = document.getElementById("proposal-include-all");
  const proposalReprocess = document.getElementById("proposal-reprocess");
  const proposalReject = document.getElementById("proposal-reject");
  const proposalDecisionSummary = document.getElementById(
    "proposal-decision-summary",
  );
  const proposalSourceInspect = document.getElementById(
    "proposal-source-inspect",
  );
  const reviewComplete = document.getElementById("review-complete");
  const reviewExplore = document.getElementById("review-explore");
  const reviewAddSource = document.getElementById("review-add-source");
  let selectedProposalId = null;
  let selectedProposalSourceId = null;
  let proposalBusy = false;
  let proposalDraftTimer = null;
  let proposalDraftSave = Promise.resolve();
  const previewCleanups = new Set();

  function clearPreviews() {
    for (const cleanup of previewCleanups) cleanup();
    previewCleanups.clear();
  }


  function proposalDecisions() {
    return [...proposalChanges.querySelectorAll(".proposal-change-decision")]
      .map((control) => control.value);
  }

  function selectedProposalChanges() {
    return [...proposalChanges.querySelectorAll(".proposal-change")].flatMap(
      (item) => {
        const decision = item.querySelector(".proposal-change-decision");
        const body = item.querySelector(".proposal-body-edit");
        if (decision?.value !== REVIEW_DECISIONS.include || !body) return [];
        return [{ index: Number(item.dataset.changeIndex), body: body.value }];
      },
    );
  }

  function currentProposalDraft() {
    return {
      changes: [...proposalChanges.querySelectorAll(".proposal-change")].map(
        (item) => ({
          index: Number(item.dataset.changeIndex),
          decision: item.querySelector(".proposal-change-decision")?.value ??
            REVIEW_DECISIONS.pending,
          body: item.querySelector(".proposal-body-edit")?.value ?? "",
        }),
      ),
    };
  }

  function saveProposalDraft(proposalId, draft) {
    proposalDraftSave = proposalDraftSave.then(async () => {
      try {
        await api(`proposals/${proposalId}/draft`, {
          method: "PUT",
          body: JSON.stringify(draft),
        });
        if (selectedProposalId === proposalId) {
          reviewStatus.textContent = "Review draft saved locally.";
        }
      } catch (error) {
        if (selectedProposalId === proposalId) {
          reviewStatus.textContent = `Draft was not saved: ${error.message}`;
        }
      }
    });
    return proposalDraftSave;
  }

  function scheduleProposalDraftSave() {
    if (!selectedProposalId || proposalBusy) return;
    clearTimeout(proposalDraftTimer);
    const proposalId = selectedProposalId;
    proposalDraftTimer = setTimeout(() => {
      proposalDraftTimer = null;
      void saveProposalDraft(proposalId, currentProposalDraft());
    }, 400);
  }

  async function flushProposalDraft() {
    if (proposalDraftTimer && selectedProposalId) {
      clearTimeout(proposalDraftTimer);
      proposalDraftTimer = null;
      await saveProposalDraft(selectedProposalId, currentProposalDraft());
    } else await proposalDraftSave;
  }

  function updateProposalApprovalControls() {
    const decisions = proposalDecisions();
    const summary = reviewDecisionSummary(decisions);
    const includedBodiesAreValid = [...proposalChanges.querySelectorAll(
      ".proposal-change",
    )].every((item) =>
      item.querySelector(".proposal-change-decision")?.value !==
        REVIEW_DECISIONS.include ||
      item.querySelector(".proposal-body-edit")?.value.trim()
    );
    const modelActions = providerCapabilities(getProviderState().phase).modelActions;
    proposalDecisionSummary.textContent = summary.pending > 0
      ? `${summary.pending} decision${
        summary.pending === 1 ? "" : "s"
      } remaining · ${summary.include} include · ${summary.exclude} exclude`
      : `${summary.include} to apply · ${summary.exclude} excluded`;
    proposalApprove.textContent = !includedBodiesAreValid
      ? "Included changes need content"
      : summary.pending > 0
      ? `Review ${summary.pending} remaining`
      : summary.include > 0
      ? `Apply ${summary.include} reviewed change${
        summary.include === 1 ? "" : "s"
      }`
      : "Include at least one change";
    proposalApprove.disabled = proposalBusy || !summary.canApprove ||
      !includedBodiesAreValid;
    proposalApprove.title =
      "Applying reviewed changes works without an AI provider.";
    proposalReprocess.disabled = proposalBusy || !modelActions;
    proposalReprocess.title = modelActions
      ? "Regenerate this pending proposal from its archived source against the current wiki."
      : "Reprocessing requires an available AI provider.";
    const allIncluded = decisions.length > 0 &&
      summary.include === decisions.length;
    proposalIncludeAll.textContent = allIncluded
      ? "All changes included"
      : "Include all changes";
    proposalIncludeAll.disabled = proposalBusy || decisions.length === 0 ||
      allIncluded;
  }

  function setProposalBusy(busy) {
    proposalBusy = busy;
    proposalReprocess.disabled = busy;
    proposalReject.disabled = busy;
    proposalList.querySelectorAll("button").forEach((control) => {
      control.disabled = busy;
    });
    proposalChanges.querySelectorAll("select, textarea").forEach((control) => {
      control.disabled = busy;
    });
    updateProposalApprovalControls();
  }

  function setProposalItemDecision(item, value, save = true) {
    const decision = item.querySelector(".proposal-change-decision");
    const body = item.querySelector(".proposal-body-edit");
    if (!decision || !body) return;
    decision.value = value;
    item.dataset.decision = value;
    body.readOnly = value !== REVIEW_DECISIONS.include;
    if (save) scheduleProposalDraftSave();
  }

  function includeAllProposalChanges() {
    const items = [...proposalChanges.querySelectorAll(".proposal-change")];
    const decisions = reviewDecisionsForEveryChange(
      items.length,
      REVIEW_DECISIONS.include,
    );
    items.forEach((item, index) => {
      setProposalItemDecision(item, decisions[index], false);
    });
    scheduleProposalDraftSave();
    updateProposalApprovalControls();
    reviewStatus.textContent = `Included all ${items.length} proposed change${
      items.length === 1 ? "" : "s"
    }. Review any edits, then apply the proposal.`;
  }

  function setProposalLocation(proposalId) {
    const url = new URL(location.href);
    url.searchParams.set("view", "review");
    if (proposalId) url.searchParams.set("proposal", String(proposalId));
    else url.searchParams.delete("proposal");
    history.replaceState({}, "", url);
  }

  function proposalEvidence(change, source) {
    const evidence = document.createElement("aside");
    evidence.className = "proposal-evidence";
    const heading = document.createElement("h4");
    heading.textContent = "Source context & provenance";
    const title = document.createElement("strong");
    title.textContent = source.title;
    const summary = document.createElement("p");
    summary.textContent = source.summary
      ? `Source summary: ${source.summary}`
      : "No source summary is available.";
    const pages = document.createElement("p");
    pages.className = "proposal-evidence-pages";
    const ranges = change.sourcePageRange;
    pages.textContent = ranges
      ? `Referenced PDF pages ${ranges}`
      : `Source type: ${source.sourceType}`;
    const inspect = document.createElement("button");
    inspect.type = "button";
    inspect.textContent = "Read source evidence";
    inspect.addEventListener("click", () => {
      void openSourcesModal(source.id, change.sourcePages?.[0]);
    });
    evidence.append(heading, title, summary, pages, inspect);
    return evidence;
  }

  function proposalChangeItem(change, index, source) {
    const item = document.createElement("li");
    item.className = "proposal-change";
    item.dataset.changeIndex = String(index);
    item.dataset.decision = REVIEW_DECISIONS.pending;
    item.dataset.pageTitle = change.page.title;
    item.dataset.action = change.action;

    const heading = document.createElement("div");
    heading.className = "proposal-change-heading";
    const action = document.createElement("span");
    action.className = "proposal-action";
    action.dataset.action = change.action;
    action.textContent = {
      new: "Create a page",
      merge: "Update a page",
      contradict: "Record a disagreement",
    }[change.action] ?? change.action;
    const title = document.createElement("strong");
    title.textContent = change.page.title;
    const type = document.createElement("small");
    type.textContent = change.page.type;
    heading.append(action, title, type);

    const decisionLabel = document.createElement("label");
    decisionLabel.className = "proposal-decision";
    decisionLabel.textContent = "Decision";
    const decision = document.createElement("select");
    decision.className = "proposal-change-decision";
    decision.setAttribute("aria-label", `Decision for ${change.page.title}`);
    for (
      const [value, label] of [
        [REVIEW_DECISIONS.pending, "Decision required"],
        [REVIEW_DECISIONS.include, "Include in wiki"],
        [REVIEW_DECISIONS.exclude, "Exclude from approval"],
      ]
    ) {
      const option = document.createElement("option");
      option.value = value;
      option.textContent = label;
      decision.appendChild(option);
    }
    decisionLabel.appendChild(decision);

    const comparison = document.createElement("div");
    comparison.className = "proposal-comparison";

    if (change.pageId) {
      const currentPanel = document.createElement("section");
      currentPanel.className = "proposal-version proposal-version-current";
      const currentHeading = document.createElement("h4");
      currentHeading.textContent = "Current content";
      const currentMarkdown = document.createElement("div");
      currentMarkdown.className = "proposal-rendered-body";
      currentMarkdown.textContent = "Loading current page...";
      const diffHeading = document.createElement("h4");
      diffHeading.textContent = "Line-by-line change map";
      const diff = document.createElement("div");
      diff.className = "proposal-text-diff";
      const proposalId = selectedProposalId;
      let timer = null;
      let controller = null;
      let sequence = 0;
      let disposed = false;
      const invalidate = () => {
        sequence++;
        clearTimeout(timer);
        controller?.abort();
      };
      previewCleanups.add(() => { disposed = true; invalidate(); });
      const refreshPreview = async () => {
        if (disposed) return;
        invalidate();
        const currentSequence = sequence;
        controller = new AbortController();
        diff.setAttribute("aria-busy", "true");
        try {
          const data = await api(`proposals/${proposalId}/preview`, {
            method: "POST", body: JSON.stringify({ index, body: proposedBody.value }),
            signal: controller.signal, refreshUsage: false,
          });
          if (disposed || currentSequence !== sequence || selectedProposalId !== proposalId || !item.isConnected) return;
          currentMarkdown.innerHTML = data.preview.currentHtml;
          diff.replaceChildren(...data.preview.diff.map((entry) => {
            const line = document.createElement("div");
            line.className = `proposal-diff-${entry.kind}`;
            line.textContent = `${entry.kind === "add" ? "+" : entry.kind === "remove" ? "−" : " "} ${entry.text}`;
            return line;
          }));
        } catch (error) {
          if (disposed || currentSequence !== sequence || selectedProposalId !== proposalId) return;
          currentMarkdown.textContent = `Current page could not be previewed: ${error.message}`;
          diff.textContent = `Change map unavailable: ${error.message}`;
        } finally {
          if (!disposed && currentSequence === sequence) diff.setAttribute("aria-busy", "false");
        }
      };
      currentPanel.append(currentHeading, currentMarkdown, diffHeading, diff);
      comparison.appendChild(currentPanel);
      queueMicrotask(() => {
        if (disposed) return;
        proposedBody.addEventListener("input", () => {
          invalidate();
          diff.textContent = "Updating change map…";
          diff.setAttribute("aria-busy", "true");
          timer = setTimeout(() => { void refreshPreview(); }, 200);
        });
        void refreshPreview();
      });
    }
    if (!change.pageId) {
      const currentPanel = document.createElement("section");
      currentPanel.className = "proposal-version proposal-version-current";
      const currentHeading = document.createElement("h4");
      currentHeading.textContent = "Current content";
      const empty = document.createElement("p");
      empty.textContent = "No wiki page exists yet.";
      currentPanel.append(currentHeading, empty);
      comparison.appendChild(currentPanel);
    }

    const proposedPanel = document.createElement("section");
    proposedPanel.className = "proposal-version proposal-version-proposed";
    const proposedHeading = document.createElement("h4");
    proposedHeading.textContent = "Proposed content";
    const proposedBody = document.createElement("textarea");
    proposedBody.className = "proposal-body-edit";
    proposedBody.value = change.page.body;
    proposedBody.rows = Math.min(
      12,
      Math.max(5, change.page.body.split("\n").length + 2),
    );
    proposedBody.setAttribute(
      "aria-label",
      `Proposed body for ${change.page.title}`,
    );
    proposedBody.readOnly = true;
    decision.addEventListener("change", () => {
      setProposalItemDecision(item, decision.value);
      updateProposalApprovalControls();
    });
    proposedBody.addEventListener("input", () => {
      scheduleProposalDraftSave();
      updateProposalApprovalControls();
    });
    proposedPanel.append(proposedHeading, proposedBody);
    comparison.appendChild(proposedPanel);

    const metadata = document.createElement("p");
    const tags = change.page.tags?.length
      ? `Tags: ${change.page.tags.join(", ")}`
      : "No tags";
    const links = change.page.links?.length
      ? `Links: ${change.page.links.join(", ")}`
      : "No explicit links";
    metadata.textContent = [tags, links].join(" · ");
    item.append(
      heading,
      decisionLabel,
      proposalEvidence(change, source),
      comparison,
      metadata,
    );

    if (change.pageId) {
      const current = document.createElement("button");
      current.type = "button";
      current.textContent = "Open current page";
      current.addEventListener("click", () => {
        loadNote(change.pageId);
      });
      item.appendChild(current);
    }
    return item;
  }

  function showProposal(proposal) {
    clearPreviews();
    selectedProposalId = proposal.id;
    selectedProposalSourceId = proposal.source.id;
    document.getElementById("proposal-source-title").textContent = proposal.source
      .title;
    document.getElementById("proposal-source-meta").textContent =
      `${proposal.source.sourceType} · ${proposal.changes.length} proposed change${
        proposal.changes.length === 1 ? "" : "s"
      }`;
    document.getElementById("proposal-source-summary").textContent = proposal
      .source.summary;
    proposalChanges.replaceChildren(
      ...proposal.changes.map((change, index) =>
        proposalChangeItem(change, index, proposal.source)
      ),
    );
    for (const draft of proposal.draft?.changes ?? []) {
      const item = proposalChanges.querySelector(
        `[data-change-index="${CSS.escape(String(draft.index))}"]`,
      );
      const body = item?.querySelector(".proposal-body-edit");
      if (!item || !body) continue;
      body.value = draft.body;
      setProposalItemDecision(item, draft.decision, false);
    }
    proposalDetail.classList.remove("hidden");
    setProposalBusy(false);
  }

  async function loadProposalDetail(proposalId, button) {
    await flushProposalDraft();
    clearPreviews();
    selectedProposalId = proposalId;
    setProposalLocation(proposalId);
    for (const item of proposalList.querySelectorAll("button")) {
      item.classList.toggle("active", item === button);
    }
    reviewStatus.textContent = "Loading proposed changes...";
    proposalDetail.classList.add("hidden");
    const finishOperation = beginOperation(
      "Loading proposed changes…",
      reviewStatus,
    );
    try {
      const data = await api(`proposals/${proposalId}`);
      if (selectedProposalId !== proposalId) return;
      showProposal(data.proposal);
      reviewStatus.textContent = data.proposal.draft
        ? "Your saved review draft was restored."
        : "Review every change before deciding.";
    } catch (error) {
      if (selectedProposalId !== proposalId) return;
      reviewStatus.textContent = error.message;
    } finally {
      finishOperation();
    }
  }

  async function loadPendingProposals(preferredId) {
    clearPreviews();
    proposalList.replaceChildren();
    proposalChanges.replaceChildren();
    proposalDetail.classList.add("hidden");
    selectedProposalId = null;
    selectedProposalSourceId = null;
    reviewStatus.textContent = "Loading pending proposals...";
    const data = await api("proposals");
    const proposals = data.proposals ?? [];
    document.getElementById("review-queue-count").textContent = String(
      proposals.length,
    );
    setShellQueueCount(
      "review-count",
      proposals.length,
      "pending review",
      "pending reviews",
    );
    onReviewCountChange(proposals.length);
    for (const proposal of proposals) {
      const item = document.createElement("li");
      const button = document.createElement("button");
      button.type = "button";
      button.className = "proposal-list-button";
      const title = document.createElement("span");
      title.textContent = proposal.source.title;
      const count = document.createElement("small");
      count.textContent = `${proposal.changes.length} proposed change${
        proposal.changes.length === 1 ? "" : "s"
      }`;
      button.append(title, count);
      button.addEventListener(
        "click",
        () => loadProposalDetail(proposal.id, button),
      );
      item.appendChild(button);
      proposalList.appendChild(item);
      if (proposal.id === preferredId) button.dataset.preferred = "true";
    }
    if (proposals.length === 0) {
      setProposalLocation(null);
      reviewStatus.textContent = "No changes are waiting for review.";
      return;
    }
    reviewStatus.textContent = `${proposals.length} proposal${
      proposals.length === 1 ? "" : "s"
    } waiting for review.`;
    const preferred = proposalList.querySelector('[data-preferred="true"]');
    (preferred ?? proposalList.querySelector("button"))?.click();
  }

  async function openReviewWorkspace(preferredId, updateHistory = true) {
    setPrimaryWorkspace("review", updateHistory);
    reviewComplete.classList.add("hidden");
    const finishOperation = beginOperation(
      "Loading the review queue…",
      reviewStatus,
    );
    try {
      await loadPendingProposals(preferredId);
    } catch (error) {
      reviewStatus.textContent = error.message;
    } finally {
      finishOperation();
    }
  }

  async function approveSelectedProposal() {
    if (!selectedProposalId) return;
    const proposalId = selectedProposalId;
    const summary = reviewDecisionSummary(proposalDecisions());
    if (summary.pending > 0) {
      reviewStatus.textContent =
        "Decide whether to include or exclude every proposed change.";
      return;
    }
    const changes = selectedProposalChanges();
    if (changes.length === 0) {
      reviewStatus.textContent = "Include at least one change before applying.";
      return;
    }
    if (changes.some((change) => !change.body.trim())) {
      reviewStatus.textContent = "Included changes must contain page content.";
      return;
    }
    const choices = [...proposalChanges.querySelectorAll(".proposal-change")]
      .map((item) => {
        const action = item.querySelector(".proposal-action")?.textContent ??
          "Change";
        const decision = item.dataset.decision === REVIEW_DECISIONS.include
          ? "Include"
          : "Exclude";
        return `${decision}: ${action} “${item.dataset.pageTitle}”`;
      });
    const confirmed = await confirmOperation({
      title: "Apply these reviewed choices?",
      description:
        `${choices.join("\n")}\n\n${summary.include} included change${
          summary.include === 1 ? "" : "s"
        } will update the wiki using the Proposed content shown. ` +
        `${summary.exclude} excluded change${summary.exclude === 1 ? "" : "s"} will not be applied.`,
      actionLabel: "Apply reviewed changes",
    });
    if (!confirmed) return;
    setProposalBusy(true);
    const finishOperation = beginOperation(
      "Applying reviewed changes…",
      reviewStatus,
    );
    let wikiChanged = false;
    reviewExplore.classList.add("hidden");
    reviewAddSource.classList.add("button-primary");
    try {
      reviewStatus.textContent = "Saving the final review draft...";
      await flushProposalDraft();
      reviewStatus.textContent = `Applying ${changes.length} reviewed change${
        changes.length === 1 ? "" : "s"
      }...`;
      const response = await fetch(
        `/api/proposals/${proposalId}/approve`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ changes }),
        },
      );
      await consumeSse(response, async (data) => {
        const labels = {
          ingesting: "Starting approval...",
          embedding: "Embedding approved pages...",
          integrated: "Approved changes applied.",
          linking: "Refreshing connections...",
          discoveries: data.discoveries?.length
            ? `${data.discoveries.length} potential connection${
              data.discoveries.length === 1 ? "" : "s"
            } found.`
            : "No new evidence-backed connections found.",
          warning: data.error,
          done: "Approval complete.",
        };
        reviewStatus.textContent = labels[data.stage] ?? data.error ?? data.stage;
        if (data.stage === "integrated") wikiChanged = true;
        if (data.stage === "discoveries" && data.discoveries?.length) {
          await openDiscoveriesModal(data.discoveries[0].id);
        }
        if (data.stage === "error") throw new Error(data.error);
      });
      await loadNoteList();
      await loadGraph();
      await loadPendingProposals();
      await refreshAppliedSourceCount();
      reviewExplore.classList.toggle("hidden", getAppliedSourceCount() < 2);
      reviewAddSource.classList.toggle("button-primary", getAppliedSourceCount() < 2);
      reviewStatus.textContent = "The wiki changed using your reviewed choices.";
      reviewComplete.classList.remove("hidden");
    } catch (error) {
      reviewStatus.textContent = error.code === "INCOMPLETE_STREAM" && wikiChanged
        ? "Reviewed changes were applied, but completion could not be confirmed. Check the wiki and review queue before retrying."
        : wikiChanged
        ? `The wiki changed, but a later refresh failed: ${error.message}`
        : error.message;
      reviewComplete.classList.toggle("hidden", !wikiChanged);
    } finally {
      finishOperation();
      setProposalBusy(false);
    }
  }

  async function rejectSelectedProposal() {
    if (!selectedProposalId) return;
    const proposalId = selectedProposalId;
    setProposalBusy(true);
    clearTimeout(proposalDraftTimer);
    proposalDraftTimer = null;
    await proposalDraftSave;
    reviewStatus.textContent = "Rejecting proposal...";
    const finishOperation = beginOperation(
      "Rejecting the proposal…",
      reviewStatus,
    );
    try {
      await api(`proposals/${proposalId}/reject`, {
        method: "POST",
        body: "{}",
      });
      await loadPendingProposals();
    } catch (error) {
      reviewStatus.textContent = error.message;
    } finally {
      finishOperation();
      setProposalBusy(false);
    }
  }

  async function reprocessSelectedProposal() {
    if (!selectedProposalId) return;
    const proposalId = selectedProposalId;
    setProposalBusy(true);
    await flushProposalDraft();
    reviewStatus.textContent =
      "Reprocessing archived source against the current wiki...";
    const finishOperation = beginOperation(
      "Reprocessing the proposal…",
      reviewStatus,
    );
    try {
      const response = await fetch(`/api/proposals/${proposalId}/reprocess`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: "{}",
      });
      await consumeSse(response, (data) => {
        const labels = {
          ingesting: "Loading the archived source...",
          extracting: "Extracting durable knowledge again...",
          distilled: "Candidate pages refreshed.",
          integrating: "Comparing with the current wiki...",
          rewriting: data.total
            ? `Refreshing page ${data.current} of ${data.total}: ${data.title}`
            : "Refreshing existing pages...",
          proposal: "Proposal refreshed against the current wiki.",
          done: "Reprocessing complete.",
          error: data.error,
        };
        reviewStatus.textContent = labels[data.stage] ?? data.stage;
        if (data.stage === "error") throw new Error(data.error);
      });
      await loadPendingProposals(proposalId);
      reviewStatus.textContent =
        "Proposal refreshed. Review every change before deciding.";
    } catch (error) {
      reviewStatus.textContent = error.message;
    } finally {
      finishOperation();
      setProposalBusy(false);
    }
  }

  reviewNavigationButton.addEventListener("click", () => {
    if (getPrimaryWorkspace() !== "review") void openReviewWorkspace();
    document.getElementById("review-title").focus({ preventScroll: true });
  });
  proposalApprove.addEventListener("click", approveSelectedProposal);
  proposalIncludeAll.addEventListener("click", includeAllProposalChanges);
  proposalReprocess.addEventListener("click", reprocessSelectedProposal);
  proposalReject.addEventListener("click", rejectSelectedProposal);
  proposalSourceInspect.addEventListener("click", () => {
    if (selectedProposalSourceId) openSourcesModal(selectedProposalSourceId);
  });
  reviewAddSource.addEventListener("click", () => {
    addSourceButton.click();
  });
  reviewExplore.addEventListener("click", () => {
    showWikiWorkspace();
    connectionsViewButton.click();
  });

  return { open: openReviewWorkspace, refreshControls: updateProposalApprovalControls };
}
