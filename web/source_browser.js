export function safeSourceUrl(value) {
  if (!value) return null;
  try {
    const url = new URL(value);
    return ["http:", "https:"].includes(url.protocol) ? url.href : null;
  } catch {
    return null;
  }
}

export function createSourceBrowser({
  api, beginOperation, showModalDialog, closeModalDialog, bindModalDismissal, loadNote,
}) {
  // --- Source provenance review ---

  const sourcesModal = document.getElementById("sources-modal");
  const sourcesStatus = document.getElementById("sources-status");
  const sourcesList = document.getElementById("sources-list");
  const sourceDetail = document.getElementById("source-detail");
  const sourceEvidence = document.getElementById("source-evidence");
  const sourceEvidenceText = document.getElementById("source-evidence-text");
  const sourceEvidenceIntegrity = document.getElementById(
    "source-evidence-integrity",
  );
  const sourceEvidenceNavigation = document.getElementById(
    "source-evidence-navigation",
  );
  const sourceEvidencePage = document.getElementById("source-evidence-page");
  const sourceEvidencePrevious = document.getElementById(
    "source-evidence-previous",
  );
  const sourceEvidenceNext = document.getElementById("source-evidence-next");
  let selectedSourceId = null;
  let selectedSourceEvidencePage = null;
  let selectedSourceEvidencePageCount = null;
  let requestedSourceEvidencePage = null;
  let requestedSourceEvidenceSourceId = null;
  let sourceEvidenceRequest = 0;

  function closeSourcesModal() {
    closeModalDialog(sourcesModal);
    selectedSourceId = null;
    requestedSourceEvidencePage = null;
    requestedSourceEvidenceSourceId = null;
    sourceEvidenceRequest++;
  }

  async function loadSourceEvidence(sourceId, page) {
    const request = ++sourceEvidenceRequest;
    selectedSourceEvidencePage = null;
    selectedSourceEvidencePageCount = null;
    sourceEvidenceNavigation.classList.add("hidden");
    sourceEvidence.classList.remove("hidden");
    sourceEvidenceText.textContent = "Verifying archived evidence...";
    sourceEvidenceIntegrity.textContent = "Checking archive integrity...";
    try {
      const query = Number.isSafeInteger(page) ? `?page=${page}` : "";
      const data = await api(`sources/${sourceId}/content${query}`);
      if (selectedSourceId !== sourceId || sourceEvidenceRequest !== request) {
        return;
      }
      sourceEvidenceText.textContent = data.text || "No extractable text.";
      sourceEvidenceIntegrity.textContent = data.extractedTextVerified
        ? "Integrity verified against the archived extraction hash."
        : "Original file integrity is verified; this older extraction predates text hashes.";
      if (data.truncated) {
        sourceEvidenceIntegrity.textContent +=
          " This long section is truncated in the reader.";
      }
      selectedSourceEvidencePage = data.page ?? null;
      selectedSourceEvidencePageCount = data.pageCount ?? null;
      sourceEvidenceNavigation.classList.toggle("hidden", !data.pageCount);
      if (data.pageCount) {
        sourceEvidencePage.textContent = data.pageLabel;
        sourceEvidencePrevious.disabled = data.page <= 1;
        sourceEvidenceNext.disabled = data.page >= data.pageCount;
      }
    } catch (error) {
      if (selectedSourceId !== sourceId || sourceEvidenceRequest !== request) {
        return;
      }
      sourceEvidenceText.textContent = "";
      sourceEvidenceIntegrity.textContent = error.message;
      sourceEvidenceNavigation.classList.add("hidden");
    }
  }

  function showSourceDetail(data) {
    document.getElementById("source-detail-title").textContent = data.title;
    document.getElementById("source-detail-meta").textContent =
      `${data.sourceType} · ${data.createdAt}`;
    document.getElementById("source-detail-summary").textContent = data.summary;

    const originalLink = document.getElementById("source-detail-link");
    const sourceUrl = safeSourceUrl(data.sourceUrl);
    if (sourceUrl) {
      originalLink.href = sourceUrl;
      originalLink.classList.remove("hidden");
    } else {
      originalLink.removeAttribute("href");
      originalLink.classList.add("hidden");
    }

    const pages = document.getElementById("source-detail-pages");
    pages.replaceChildren();
    for (const page of data.pages ?? []) {
      const item = document.createElement("li");
      const button = document.createElement("button");
      button.type = "button";
      button.textContent = page.title;
      button.addEventListener("click", () => {
        closeSourcesModal();
        loadNote(page.id);
      });
      const action = document.createElement("small");
      action.textContent = page.sourcePageRange
        ? `${page.action} · source pages ${page.sourcePageRange}`
        : page.action;
      item.append(button, action);
      pages.appendChild(item);
    }
    if (!data.pages?.length) {
      const item = document.createElement("li");
      item.textContent = "No derived pages are recorded.";
      pages.appendChild(item);
    }
    sourceDetail.classList.remove("hidden");
  }

  async function loadSourceDetail(sourceId, button) {
    selectedSourceId = sourceId;
    for (const item of sourcesList.querySelectorAll("button")) {
      item.classList.toggle("active", item === button);
    }
    sourcesStatus.textContent = "Loading source provenance...";
    const finishOperation = beginOperation(
      "Loading source provenance…",
      sourcesStatus,
    );
    try {
      const data = await api(`sources/${sourceId}`);
      if (selectedSourceId !== sourceId) return;
      showSourceDetail(data);
      const requestedPage = requestedSourceEvidenceSourceId === sourceId
        ? requestedSourceEvidencePage
        : null;
      requestedSourceEvidencePage = null;
      requestedSourceEvidenceSourceId = null;
      await loadSourceEvidence(sourceId, requestedPage);
      sourcesStatus.textContent = "";
    } catch (error) {
      if (selectedSourceId !== sourceId) return;
      sourceDetail.classList.add("hidden");
      sourcesStatus.textContent = error.message;
    } finally {
      finishOperation();
    }
  }

  async function openSourcesModal(preferredSourceId, preferredPage = null) {
    requestedSourceEvidencePage = preferredPage;
    requestedSourceEvidenceSourceId = preferredSourceId ?? null;
    showModalDialog(sourcesModal);
    sourcesList.replaceChildren();
    sourceDetail.classList.add("hidden");
    sourcesStatus.textContent = "Loading sources...";
    const finishOperation = beginOperation(
      "Loading source provenance…",
      sourcesStatus,
    );
    try {
      const data = await api("sources");
      const sources = data.sources ?? [];
      for (const source of sources) {
        const item = document.createElement("li");
        const button = document.createElement("button");
        button.type = "button";
        button.className = "source-list-button";
        button.dataset.sourceId = String(source.id);
        const title = document.createElement("span");
        title.textContent = source.title;
        const count = document.createElement("small");
        count.textContent = `${source.pageCount} derived page${
          source.pageCount === 1 ? "" : "s"
        }`;
        button.append(title, count);
        button.addEventListener(
          "click",
          () => loadSourceDetail(source.id, button),
        );
        item.appendChild(button);
        sourcesList.appendChild(item);
      }
      if (sources.length === 0) {
        sourcesStatus.textContent = "No sources have been ingested yet.";
        return;
      }
      sourcesStatus.textContent = `${sources.length} source${
        sources.length === 1 ? "" : "s"
      }`;
      const preferred = preferredSourceId === undefined
        ? null
        : sourcesList.querySelector(
          `button[data-source-id="${CSS.escape(String(preferredSourceId))}"]`,
        );
      (preferred ?? sourcesList.querySelector("button"))?.click();
    } catch (error) {
      sourcesStatus.textContent = error.message;
    } finally {
      finishOperation();
    }
  }

  document.getElementById("sources-open-btn").addEventListener(
    "click",
    () => openSourcesModal(),
  );
  document.getElementById("sources-close").addEventListener(
    "click",
    closeSourcesModal,
  );
  bindModalDismissal(sourcesModal, closeSourcesModal);
  sourceEvidencePrevious.addEventListener("click", () => {
    if (selectedSourceId && selectedSourceEvidencePage > 1) {
      void loadSourceEvidence(selectedSourceId, selectedSourceEvidencePage - 1);
    }
  });
  sourceEvidenceNext.addEventListener("click", () => {
    if (
      selectedSourceId &&
      selectedSourceEvidencePage < selectedSourceEvidencePageCount
    ) {
      void loadSourceEvidence(selectedSourceId, selectedSourceEvidencePage + 1);
    }
  });

  return { open: openSourcesModal };
}
