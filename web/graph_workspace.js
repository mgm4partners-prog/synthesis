import { createGraphRenderer } from "./graph_renderer.js";
import { providerCapabilities } from "./provider_readiness.js";

export function createGraphWorkspace({
  api, getConfig, isVisible, loadNote, onClearSearch,
  getProviderState, getPendingDiscoveryCount,
}) {
  const graphElement = document.getElementById("graph");
  const graphSearchContext = document.getElementById("graph-search-context");
  const graphSearchSummary = document.getElementById("graph-search-summary");
  const graphSearchLegend = document.getElementById("legend-search-match");
  const graphFocusContext = document.getElementById("graph-focus-context");
  const graphFocusSummary = document.getElementById("graph-focus-summary");
  const graphFocusOpen = document.getElementById("graph-focus-open");
  const graphPageFilter = document.getElementById("graph-page-filter");
  const graphPageList = document.getElementById("graph-page-list");
  const graphPageCount = document.getElementById("graph-page-count");
  const graphDirectoryTitle = document.getElementById("graph-directory-title");
  const connectionFilter = document.getElementById("connection-filter");
  const connectionGroups = document.getElementById("connection-groups");
  const breadth = document.getElementById("semantic-neighbours-slider");
  const breadthLabel = document.getElementById("semantic-neighbours-value");
  graphPageFilter.maxLength = 500;
  connectionFilter.maxLength = 500;
  let view = { nodes: [], links: [], directory: { rows: [], total: 0 }, connectionGroups: [] };
  let search = null;
  let focusId = null;
  let unavailable = false;
  let request = null;
  let requestSequence = 0;
  let refreshTimer = null;
  let redrawPending = false;

  const renderer = createGraphRenderer({
    graphElement, getConfig, getFocusId: () => focusId,
    setGraphFocus: setFocus, clearGraphFocus: clearFocus,
    renderGraphPageList: renderDirectory,
  });

  function show() {
    renderer.render({
      graphData: {
        nodes: view.nodes.map((node) => ({ ...node })),
        links: view.links.map((link) => ({ ...link })),
      },
      graphSearch: search,
      unavailable,
    });
  }

  function invalidate() {
    requestSequence++;
    request?.abort();
    clearTimeout(refreshTimer);
  }

  async function refresh(redraw = true) {
    redrawPending ||= redraw;
    invalidate();
    const sequence = requestSequence;
    const controller = new AbortController();
    request = controller;
    const params = new URLSearchParams({ view: "1", breadth: breadth.value });
    if (search) params.set("matches", search.resultIds.join(","));
    if (focusId !== null) params.set("focus", String(focusId));
    if (graphPageFilter.value.trim()) params.set("pageQuery", graphPageFilter.value.trim());
    if (connectionFilter.value.trim()) params.set("connectionQuery", connectionFilter.value.trim());
    graphPageList.setAttribute("aria-busy", "true");
    connectionGroups.setAttribute("aria-busy", "true");
    try {
      const data = await api(`graph?${params}`, { signal: controller.signal });
      if (sequence !== requestSequence) return;
      const recovering = unavailable;
      view = data;
      unavailable = false;
      focusId = data.focusId;
      if (search) search.matchedIds = new Set(data.matchedIds);
      renderDirectory();
      renderContexts();
      renderConnections();
      if ((redrawPending || recovering) && isVisible()) show();
      else renderer.refreshFocus();
      redrawPending = false;
    } catch (error) {
      if (sequence !== requestSequence || controller.signal.aborted) return;
      unavailable = true;
      renderer.stop();
      graphPageCount.textContent = "Connections unavailable. Refresh to retry.";
      graphPageList.replaceChildren();
      connectionGroups.textContent = "Connections are temporarily unavailable. Refresh to retry.";
      graphFocusContext.classList.add("hidden");
      if (isVisible()) show();
      throw error;
    } finally {
      if (sequence === requestSequence) {
        request = null;
        graphPageList.setAttribute("aria-busy", "false");
        connectionGroups.setAttribute("aria-busy", "false");
      }
    }
  }

  function scheduleRefresh(redraw = false) {
    redrawPending ||= redraw;
    invalidate();
    refreshTimer = setTimeout(() => { void refresh(false).catch(() => {}); }, 180);
  }

  function setFocus(id) {
    if (!view.nodes.some((node) => node.id === id)) return;
    focusId = id;
    graphPageFilter.value = "";
    renderer.refreshFocus();
    graphPageCount.textContent = "Loading connected pages…";
    graphFocusContext.classList.remove("hidden");
    graphFocusSummary.textContent = "Loading connected pages…";
    void refresh(false).catch(() => {});
  }

  function clearFocus() {
    const restoreFocus = graphFocusContext.contains(document.activeElement);
    focusId = null;
    graphFocusContext.classList.add("hidden");
    graphFocusSummary.textContent = "";
    graphPageFilter.value = "";
    renderer.refreshFocus();
    void refresh(false).catch(() => {});
    if (restoreFocus) graphPageFilter.focus({ preventScroll: true });
  }

  function renderDirectory() {
    graphDirectoryTitle.textContent = focusId === null ? "Pages in this view" : "Connected pages";
    const { rows, total } = view.directory;
    graphPageCount.textContent = unavailable
      ? "Connections unavailable. Refresh to retry."
      : total === 0 && focusId !== null
      ? "No connections at the current suggestion setting."
      : `${rows.length} of ${total} pages${graphPageFilter.value.trim() ? " match this filter" : ""}`;
    graphPageList.replaceChildren();
    if (unavailable) return;
    for (const row of rows) {
      const item = document.createElement("li");
      const button = document.createElement("button");
      button.type = "button";
      button.dataset.pageId = String(row.id);
      const title = document.createElement("span");
      title.textContent = row.title;
      button.appendChild(title);
      const detail = document.createElement("small");
      detail.textContent = [
        search?.matchedIds.has(row.id) ? "Search match" : "",
        ...(row.kinds ?? []).map((kind) => kind === "explicit"
          ? "Reviewed wiki link" : "Semantic suggestion · similarity only"),
      ].filter(Boolean).join(" · ");
      if (detail.textContent) button.appendChild(detail);
      item.appendChild(button);
      graphPageList.appendChild(item);
    }
  }

  function renderContexts() {
    graphSearchContext.classList.toggle("hidden", search === null);
    graphSearchLegend.classList.toggle("hidden", search === null);
    const matches = search?.matchedIds.size ?? 0;
    const related = Math.max(0, view.nodes.length - matches);
    graphSearchSummary.textContent = search
      ? `“${search.query}” · ${matches} matching page${matches === 1 ? "" : "s"} · ${related} directly connected page${related === 1 ? "" : "s"}`
      : "";
    const focused = view.nodes.find((node) => node.id === focusId);
    graphFocusContext.classList.toggle("hidden", !focused);
    graphFocusSummary.textContent = focused
      ? `Focused on “${focused.title}” · ${view.focusConnections} visible connection${view.focusConnections === 1 ? "" : "s"}`
      : "";
  }

  function renderProposalAction() {
    const button = document.getElementById("connection-proposals-open");
    const count = getPendingDiscoveryCount();
    const provider = getProviderState();
    button.textContent = count > 0
      ? `Review ${count} relationship proposal${count === 1 ? "" : "s"}`
      : providerCapabilities(provider.phase).modelActions
      ? "Compare sources for relationship proposals"
      : provider.mode === "remote"
      ? "Check AI provider to compare sources"
      : "Set up local AI to compare sources";
  }

  function renderConnections() {
    renderProposalAction();
    if (unavailable) return;
    connectionGroups.replaceChildren();
    for (const group of view.connectionGroups) {
      const section = document.createElement("section");
      section.className = "connection-group";
      section.dataset.state = group.state;
      const heading = document.createElement("h4");
      heading.textContent = `${group.heading} (${group.total})`;
      section.appendChild(heading);
      const list = document.createElement("ul");
      for (const row of group.rows) {
        const item = document.createElement("li");
        item.className = "connection-row";
        const title = document.createElement("strong");
        title.textContent = row.pages.map((page) => page.title).join(" ↔ ");
        const explanation = document.createElement("p");
        explanation.textContent = row.explanation;
        const actions = document.createElement("div");
        for (const page of row.pages) {
          const button = document.createElement("button");
          button.type = "button";
          button.textContent = `Open ${page.title}`;
          button.addEventListener("click", () => void loadNote(page.id));
          actions.appendChild(button);
        }
        item.append(title, explanation, actions);
        list.appendChild(item);
      }
      section.appendChild(list);
      if (group.total === 0 || group.total > group.rows.length) {
        const detail = document.createElement("p");
        detail.textContent = group.total === 0
          ? connectionFilter.value.trim() ? "No matching page pairs." : group.empty
          : `Showing ${group.rows.length} of ${group.total}. Filter by page title to find more.`;
        section.appendChild(detail);
      }
      connectionGroups.appendChild(section);
    }
  }

  breadth.addEventListener("input", () => {
    breadthLabel.textContent = breadth.value;
    scheduleRefresh(true);
  });
  graphPageFilter.addEventListener("input", () => scheduleRefresh());
  connectionFilter.addEventListener("input", () => scheduleRefresh());
  document.getElementById("graph-search-clear").addEventListener("click", onClearSearch);
  document.getElementById("graph-focus-clear").addEventListener("click", clearFocus);
  graphFocusOpen.addEventListener("click", () => {
    if (focusId !== null) void loadNote(focusId);
  });
  graphPageList.addEventListener("click", (event) => {
    const button = event.target.closest("button[data-page-id]");
    if (!button) return;
    renderer.setAutoFit(false);
    setFocus(Number(button.dataset.pageId));
    renderer.reveal(focusId);
    graphFocusOpen.focus({ preventScroll: true });
  });

  return {
    load: refresh, show, renderProposalAction,
    resize: () => renderer.resize(), stop: () => renderer.stop(),
    fit: () => renderer.fit(), setAutoFit: (value) => renderer.setAutoFit(value),
    clearFocus,
    get hasFocus() { return focusId !== null; },
    get hasSearch() { return search !== null; },
    search(query, resultIds) {
      search = { query, resultIds, matchedIds: new Set() };
      return refresh();
    },
    clearSearch(refreshView = true) {
      invalidate();
      search = null;
      focusId = null;
      graphPageFilter.value = "";
      if (refreshView) return refresh();
      renderContexts();
      return Promise.resolve();
    },
  };
}
