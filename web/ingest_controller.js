import { classifyIngestSource, parseManualVideoQueue,
  parseTrustedVideoBatch, trustedBatchConfirmation } from "./ingest_source.js";
import { ingestProgress } from "./review_workflow.js";
import { providerCapabilities } from "./provider_readiness.js";

export function createIngestController({
  beginOperation, consumeSse, getConfig, isSourceOpen, getProviderState,
  updateShell, openReviewWorkspace, loadNoteList, loadGraph, refreshShellCounts,
}) {
  const addSourceButton = document.getElementById("add-source-btn");
  const ingestCancelButton = document.getElementById("ingest-cancel-btn");
  let activeIngestController = null;
  // --- Ingest with SSE progress ---

  const ingestSourceType = document.getElementById("ingest-source-type");
  const sourceChoiceButtons = [...document.querySelectorAll(
    "[data-source-choice]",
  )];
  const sourceChoiceHelp = document.getElementById("source-choice-help");
  const sourceAvailability = document.getElementById("source-availability");
  const sourceFileHelp = document.getElementById("source-file-help");
  let sourceChoice = "file";
  const ingestInput = document.getElementById("ingest-input");
  const ingestStages = document.getElementById("ingest-stages");
  const ingestFileInput = document.getElementById("ingest-file");
  const ingestTitleInput = document.getElementById("ingest-title");
  const trustedBatchControls = document.getElementById(
    "trusted-batch-controls",
  );
  const manualQueueControls = document.getElementById("manual-queue-controls");
  const manualQueueList = document.getElementById("manual-queue-list");
  const trustedBatchConfirmationInput = document.getElementById(
    "trusted-batch-confirmation",
  );
  const ingestPlaceholders = {
    auto: "Paste source text or a YouTube ID or URL...",
    text: "Paste source text...",
    video: "Paste a YouTube video ID or URL...",
    playlist: "Paste a YouTube playlist ID or URL...",
    queue: "Paste one YouTube video ID or URL per line...",
    "trusted-batch": "Paste one YouTube video ID or URL per line...",
  };

  function isTrustedBatchMode() {
    return ingestSourceType.value === "trusted-batch";
  }

  function isManualQueueMode() {
    return ingestSourceType.value === "queue";
  }

  function renderManualQueueItems(urls) {
    manualQueueList.replaceChildren(...urls.map((url, index) => {
      const item = document.createElement("li");
      item.dataset.queueIndex = String(index);
      item.dataset.state = "waiting";
      const source = document.createElement("span");
      source.textContent = url;
      const state = document.createElement("small");
      state.textContent = "Waiting";
      item.append(source, state);
      return item;
    }));
  }

  function updateManualQueueItem(current, state, detail) {
    const item = manualQueueList.querySelector(
      `[data-queue-index="${Number(current) - 1}"]`,
    );
    if (!item) return;
    item.dataset.state = state;
    item.querySelector("small").textContent = detail;
  }

  function renderIngestMode() {
    const automatic = isTrustedBatchMode();
    const queued = isManualQueueMode();
    const fileMode = sourceChoice === "file" && !automatic && !queued;
    ingestInput.placeholder = ingestSourceType.value === "auto"
      ? sourceChoice === "video"
        ? ingestPlaceholders.video
        : ingestPlaceholders.text
      : ingestPlaceholders[ingestSourceType.value];
    sourceChoiceButtons.forEach((button) => {
      button.setAttribute(
        "aria-pressed",
        String(button.dataset.sourceChoice === sourceChoice),
      );
    });
    sourceChoiceHelp.textContent = automatic || queued
      ? "Paste one YouTube video link or ID per line. Advanced queue safeguards still apply."
      : sourceChoice === "file"
      ? "Choose a PDF, Markdown, or text file from this device."
      : sourceChoice === "video"
      ? "Paste a YouTube video link or ID. The recording must have extractable captions."
      : "Paste the source text you want to turn into wiki pages.";
    sourceAvailability.textContent = sourceChoice === "video" || queued ||
        automatic
      ? getConfig().youtubeAvailable === false
        ? "YouTube is unavailable: install yt-dlp beside Synthesis or on PATH, then reopen the app."
        : getConfig().youtubeAvailable === true
        ? "YouTube helper is available. Captions are checked during source preparation."
        : "Checking whether the YouTube helper is available…"
      : "";
    sourceFileHelp.textContent = fileMode
      ? "PDFs need selectable text. Synthesis checks extraction before drafting changes; run OCR first for scanned pages."
      : "";
    ingestInput.classList.toggle("hidden", fileMode);
    document.getElementById("ingest-input-label").classList.toggle(
      "hidden",
      fileMode,
    );
    document.getElementById("ingest-input-label").textContent = automatic
      ? "Trusted YouTube videos · one ID or URL per line"
      : queued
      ? "Queued YouTube videos · one ID or URL per line"
      : sourceChoice === "video"
      ? "YouTube video link or ID"
      : "Source text";
    document.getElementById("source-file-row").classList.toggle(
      "hidden",
      !fileMode,
    );
    document.getElementById("ingest-title-label").classList.toggle(
      "hidden",
      automatic || queued,
    );
    ingestTitleInput.classList.toggle("hidden", automatic || queued);
    trustedBatchControls.classList.toggle("hidden", !automatic);
    manualQueueControls.classList.toggle("hidden", !queued);
    document.getElementById("ingest-final-step-title").textContent = automatic
      ? "Apply validated changes"
      : "Ready for review";
    document.getElementById("ingest-final-step-detail").textContent = automatic
      ? "No proposal-by-proposal review"
      : "Nothing changes automatically";
    document.getElementById("ingest-progress-note").textContent = automatic
      ? "Stop safely and submit the same list to resume; completed sources are skipped."
      : queued
      ? "Stop safely and submit the same list to resume; existing proposals are reused."
      : "Completed proposals remain available in Review.";
    document.getElementById("ingest-btn").textContent = automatic
      ? "Start automatic batch"
      : queued
      ? "Queue for review"
      : "Prepare for review";

    if (queued) {
      let urls = [];
      try {
        urls = parseManualVideoQueue(ingestInput.value);
      } catch { /* an empty queue has no rows */ }
      renderManualQueueItems(urls);
    } else {
      manualQueueList.replaceChildren();
    }

    if (automatic || queued) {
      ingestFileInput.value = "";
      document.getElementById("ingest-file-name").textContent = "";
    }
    if (automatic) {
      let phrase = "the confirmation shown after adding videos";
      try {
        phrase = trustedBatchConfirmation(
          parseTrustedVideoBatch(ingestInput.value).length,
        );
      } catch { /* an empty list has no confirmation yet */ }
      document.getElementById("trusted-batch-confirmation-phrase").textContent =
        phrase;
    }
  }

  sourceChoiceButtons.forEach((button) => {
    button.addEventListener("click", () => {
      sourceChoice = button.dataset.sourceChoice;
      ingestSourceType.value = "auto";
      renderIngestMode();
      resetIngestProgress();
      (sourceChoice === "file" ? ingestFileInput : ingestInput).focus();
    });
  });

  function renderIngestProgress(stage) {
    const progress = ingestProgress(stage);
    for (const step of ingestStages.querySelectorAll("[data-ingest-step]")) {
      step.dataset.state = progress[step.dataset.ingestStep];
    }
  }

  async function sourceFilePreflight(file) {
    if (!/\.(?:pdf|md|markdown|txt)$/iu.test(file.name)) {
      return "Choose a PDF, Markdown, or text file.";
    }
    if (file.size > 25 * 1024 * 1024) {
      return "The file exceeds the 25 MiB upload limit.";
    }
    if (/\.pdf$/iu.test(file.name)) {
      try {
        const signature = new Uint8Array(await file.slice(0, 5).arrayBuffer());
        if (String.fromCharCode(...signature) !== "%PDF-") {
          return "This file is not a PDF. Choose a valid PDF or export it again.";
        }
      } catch {
        return "The selected PDF could not be read.";
      }
    }
    return null;
  }

  function resetIngestProgress() {
    if (ingestInput.disabled) return;
    renderIngestProgress(null);
    document.getElementById("ingest-status").textContent = "";
  }

  addSourceButton.addEventListener("click", () => {
    const file = document.getElementById("ingest-file").files?.[0];
    if (isSourceOpen() && !ingestInput.value.trim() && !file) {
      resetIngestProgress();
    }
  });
  ingestInput.addEventListener("input", () => {
    resetIngestProgress();
    renderIngestMode();
  });

  ingestSourceType.addEventListener("change", () => {
    if (ingestSourceType.value !== "auto") {
      sourceChoice = ingestSourceType.value === "text" ? "text" : "video";
    }
    trustedBatchConfirmationInput.value = "";
    renderIngestMode();
    resetIngestProgress();
  });

  renderIngestMode();

  document.getElementById("ingest-btn").addEventListener("click", async () => {
    const input = ingestInput;
    const titleInput = ingestTitleInput;
    const fileInput = ingestFileInput;
    const status = document.getElementById("ingest-status");
    const source = sourceChoice === "file" ? "" : input.value.trim();
    const sourceType = ingestSourceType.value;
    const automatic = sourceType === "trusted-batch";
    const queued = sourceType === "queue";
    const title = titleInput.value.trim();
    const file = sourceChoice === "file" && !automatic && !queued
      ? fileInput.files?.[0]
      : null;
    if (!source && !file) {
      status.textContent = sourceChoice === "file"
        ? "Choose a file to prepare for review."
        : "Add source text or a YouTube link to prepare for review.";
      return;
    }
    if ((sourceChoice === "video" || automatic || queued) &&
      getConfig().youtubeAvailable === false) {
      status.textContent =
        "YouTube is unavailable. Install yt-dlp beside Synthesis or on PATH, then reopen the app.";
      return;
    }
    if (file) {
      const fileError = await sourceFilePreflight(file);
      if (fileError) {
        status.textContent = fileError;
        return;
      }
    }
    let trustedUrls = [];
    let queuedUrls = [];
    if (queued) {
      try {
        queuedUrls = parseManualVideoQueue(source);
      } catch (err) {
        status.textContent = err.message;
        return;
      }
    }
    if (automatic) {
      try {
        trustedUrls = parseTrustedVideoBatch(source);
        const expected = trustedBatchConfirmation(trustedUrls.length);
        if (trustedBatchConfirmationInput.value !== expected) {
          status.textContent = `Type “${expected}” exactly to start this batch.`;
          trustedBatchConfirmationInput.focus();
          return;
        }
      } catch (err) {
        status.textContent = err.message;
        return;
      }
    }
    if (source && file) {
      status.textContent = "Choose a file or paste a source, not both.";
      return;
    }

    input.disabled = true;
    titleInput.disabled = true;
    ingestSourceType.disabled = true;
    sourceChoiceButtons.forEach((button) => button.disabled = true);
    fileInput.disabled = true;
    trustedBatchConfirmationInput.disabled = true;
    document.getElementById("ingest-btn").disabled = true;
    const requestController = new AbortController();
    activeIngestController = requestController;
    ingestCancelButton.disabled = false;
    ingestCancelButton.classList.remove("hidden");
    renderIngestProgress("ingesting");
    const finishOperation = beginOperation(
      automatic
        ? "Running the trusted source batch…"
        : "Preparing the source for review…",
      status,
    );

    let completed = false;
    let stagedProposalId = null;
    let ingestWarning = null;
    let batchSummary = null;
    let queueSummary = null;
    let firstQueuedProposalId = null;

    try {
      const classifiedSource = automatic || queued || file
        ? null
        : classifyIngestSource(
          source,
          sourceType === "auto" && sourceChoice !== "file"
            ? sourceChoice === "video" ? "video" : "text"
            : sourceType,
        );
      const endpoint = automatic
        ? "/api/ingest/batch"
        : queued
        ? "/api/ingest/queue"
        : file
        ? "/api/ingest/file"
        : classifiedSource.kind === "playlist"
        ? "/api/ingest/playlist"
        : "/api/ingest";
      let request;
      if (automatic) {
        request = {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            urls: trustedUrls,
            reviewMode: "automatic",
            confirm: trustedBatchConfirmationInput.value,
          }),
        };
      } else if (queued) {
        request = {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ urls: queuedUrls, reviewMode: "manual" }),
        };
      } else if (file) {
        const form = new FormData();
        form.set("file", file);
        if (title) form.set("title", title);
        request = { method: "POST", body: form };
      } else {
        const body = classifiedSource.kind === "text"
          ? { text: classifiedSource.value, ...(title ? { title } : {}) }
          : { url: classifiedSource.value };
        request = {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        };
      }
      request.signal = requestController.signal;
      const res = await fetch(endpoint, request);

      await consumeSse(res, async (data) => {
        if (data.stage === "warning") ingestWarning = data.error;
        if (data.stage !== "warning" && data.stage !== "error") {
          renderIngestProgress(data.stage);
        }
        const labels = {
          ingesting: "Downloading or reading source...",
          ingested: "Source ready",
          extracting: "Extracting durable knowledge...",
          distilling: data.title,
          distilled: "Candidate pages prepared",
          integrating: "Comparing with the compiled wiki...",
          rewriting: data.total
            ? `Evolving page ${data.current} of ${data.total}: ${data.title}`
            : "Evolving existing pages...",
          batch_started:
            `Automatic batch started · ${data.total} trusted sources · ${data.providerMode} provider`,
          batch_source: `Reading source ${data.current} of ${data.total}...`,
          automatic_proposal:
            `Applying source ${data.current} of ${data.total} (${data.new} new, ${data.merge} merge, ${data.contradict} contradict)...`,
          automatic_applied:
            `Applied source ${data.current} of ${data.total} (${data.new} new, ${data.merge} merge, ${data.contradict} contradict)`,
          batch_skipped:
            `Skipped source ${data.current} of ${data.total}: already applied`,
          synthesizing:
            `Comparing ${data.pageCount} pages across all trusted sources...`,
          synthesis_progress:
            `Reviewing cross-source candidate group ${data.current} of ${data.total}...`,
          batch_complete:
            `Batch complete · ${data.applied} applied · ${data.skipped} already present`,
          queue_started: `Queue started · ${data.total} source${
            data.total === 1 ? "" : "s"
          }`,
          queue_source: `Preparing source ${data.current} of ${data.total}...`,
          queue_proposal: data.existing
            ? `Source ${data.current} already has a proposal waiting for review.`
            : `Source ${data.current} is ready for review.`,
          queue_skipped: data.reason === "rejected"
            ? `Source ${data.current} already has a rejected proposal.`
            : `Source ${data.current} was already applied.`,
          queue_failed:
            `Source ${data.current} failed: ${data.error}. It can be retried.`,
          queue_complete:
            `Queue complete · ${data.staged} new · ${data.existing} existing · ${data.failed} failed`,
          proposal:
            `Ready for review (${data.new} new, ${data.merge} merge, ${data.contradict} contradict)`,
          warning: data.error,
          done: ingestWarning
            ? `Completed with warning: ${ingestWarning}`
            : batchSummary
            ? `Batch complete · ${batchSummary.applied} applied · ${batchSummary.skipped} already present`
            : queueSummary
            ? `Queue complete · ${queueSummary.staged} new proposals · ${queueSummary.existing} existing · ${queueSummary.failed} failed`
            : stagedProposalId
            ? "Proposal ready for review. No wiki pages changed yet."
            : `${data.notes?.length ?? 0} existing pages found.`,
          error: data.error,
        };
        status.textContent = labels[data.stage] ?? data.stage;
        if (data.stage === "proposal") {
          stagedProposalId = data.proposal?.id;
          updateShell({ type: "close-source" });
          await openReviewWorkspace(stagedProposalId);
        }
        if (data.stage === "queue_source") {
          updateManualQueueItem(data.current, "processing", "Processing…");
        }
        if (data.stage === "queue_proposal") {
          firstQueuedProposalId ??= data.proposalId;
          updateManualQueueItem(
            data.current,
            "ready",
            data.existing ? "Existing proposal" : "Ready for review",
          );
        }
        if (data.stage === "queue_skipped") {
          updateManualQueueItem(
            data.current,
            "ready",
            data.reason === "rejected" ? "Already rejected" : "Already applied",
          );
        }
        if (data.stage === "queue_failed") {
          updateManualQueueItem(data.current, "failed", "Failed · retryable");
        }
        if (data.stage === "batch_complete") batchSummary = data;
        if (data.stage === "queue_complete") queueSummary = data;
        if (data.stage === "done") {
          completed = true;
          if (queued && firstQueuedProposalId && queueSummary?.failed === 0) {
            updateShell({ type: "close-source" });
            await openReviewWorkspace(firstQueuedProposalId);
          } else if (!stagedProposalId) {
            await loadNoteList();
            await loadGraph();
          }
          await refreshShellCounts();
        }
        if (data.stage === "error") throw new Error(data.error);
      });
    } catch (err) {
      status.textContent = requestController.signal.aborted
        ? "Stop requested. Completed sources and proposals are preserved; submit the same input to resume."
        : automatic
        ? `Automatic batch stopped: ${err.message}`
        : queued
        ? `Queue stopped: ${err.message}`
        : `Could not prepare source: ${err.message}`;
    } finally {
      finishOperation();
      if (activeIngestController === requestController) {
        activeIngestController = null;
      }
      ingestCancelButton.classList.add("hidden");
      ingestCancelButton.disabled = false;
      input.disabled = false;
      titleInput.disabled = false;
      ingestSourceType.disabled = false;
      sourceChoiceButtons.forEach((button) => button.disabled = false);
      fileInput.disabled = false;
      trustedBatchConfirmationInput.disabled = false;
      document.getElementById("ingest-btn").disabled = !providerCapabilities(
        getProviderState().phase,
      ).modelActions;
      if (completed && (!queued || queueSummary?.failed === 0)) {
        input.value = "";
        titleInput.value = "";
        fileInput.value = "";
        trustedBatchConfirmationInput.value = "";
        document.getElementById("ingest-file-name").textContent = "";
      }
      if (!queued || queueSummary?.failed === 0) renderIngestMode();
    }
  });

  ingestCancelButton.addEventListener("click", () => {
    if (!activeIngestController) return;
    ingestCancelButton.disabled = true;
    document.getElementById("ingest-status").textContent =
      "Stopping after the current source or model step...";
    activeIngestController.abort();
  });

  document.getElementById("ingest-file").addEventListener("change", async (event) => {
    const file = event.target.files?.[0];
    document.getElementById("ingest-file-name").textContent = file
      ? file.name
      : "";
    resetIngestProgress();
    if (file) {
      const error = await sourceFilePreflight(file);
      if (event.target.files?.[0] === file) {
        sourceFileHelp.textContent = error ??
          (/\.pdf$/iu.test(file.name)
            ? "PDF selected. Synthesis will extract selectable text before asking AI to draft changes. Scanned or encrypted PDFs need OCR or decryption first."
            : "File selected. This prepares proposed wiki changes for your review.");
      }
    }
  });

  document.getElementById("ingest-input").addEventListener("keydown", (e) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      document.getElementById("ingest-btn").click();
    }
  });
  document.getElementById("ingest-title").addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      document.getElementById("ingest-btn").click();
    }
  });

  return { render: renderIngestMode, get active() { return activeIngestController !== null; } };
}
