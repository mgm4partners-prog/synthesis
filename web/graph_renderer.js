import { graphFitTransform, graphLabelLayout, graphLabelLines,
  seededGraphRandom } from "./graph_layout.js";

const { forceCenter, forceCollide, forceLink, forceManyBody, forceSimulation,
  select, drag, zoom, zoomIdentity } = globalThis.d3;

// D3 owns screen geometry and interaction; callers supply graph data and focus.
export function createGraphRenderer({
  graphElement, getConfig, getFocusId, setGraphFocus, clearGraphFocus,
  renderGraphPageList, openNote,
}) {
  let simulation = null;
  let generation = 0;
  let graphAutoFitPending = false;
  let refreshGraphFocusHighlight = () => {};
  let refreshGraphPositions = () => {};
  let revealGraphNode = () => {};
  let fitGraphToViewport = () => {};

  function stop() {
    generation++;
    simulation?.stop();
    graphElement.setAttribute("aria-busy", "false");
  }

  function stopForInteraction() {
    graphAutoFitPending = false;
    stop();
  }

  function resize() {
    const width = Math.max(graphElement.clientWidth, 1);
    const height = Math.max(graphElement.clientHeight, 1);
    const viewport = graphElement.viewBox.baseVal;
    if (viewport.width === width && viewport.height === height) return;
    select(graphElement).attr("viewBox", `0 0 ${width} ${height}`);
    if (simulation) {
      simulation.force("center", forceCenter(width / 2, height / 2));
      if (graphElement.getAttribute("aria-busy") === "true" &&
        !matchMedia("(prefers-reduced-motion: reduce)").matches) {
        // Initial ResizeObserver delivery must not cool a new layout early.
        simulation.alpha(Math.max(simulation.alpha(), 0.12)).restart();
      }
    }
    refreshGraphPositions();
  }

  const tooltip = select("#graph-tooltip");

  function render({ graphData, graphSearch, unavailable: graphUnavailable }) {
    stop();
    const generationAtRender = generation;
    const svg = select(graphElement);
    refreshGraphFocusHighlight = () => {};
    refreshGraphPositions = () => {};
    revealGraphNode = (_id) => {};
    fitGraphToViewport = () => {};
    tooltip.classed("hidden", true);
    const panel = document.getElementById("graph-panel");
    if (panel.classList.contains("hidden")) return;
    simulation?.stop();
    const width = Math.max(graphElement.clientWidth, 1);
    const height = Math.max(graphElement.clientHeight, 1);
    svg.attr("viewBox", `0 0 ${width} ${height}`);
    svg.selectAll("*").remove();
    svg.on(".graph-labels", null);
    renderGraphPageList();
    svg.on("dblclick.graph-focus", (event) => {
      if (event.target !== svg.node()) return;
      event.preventDefault();
      clearGraphFocus();
    });

    if (graphUnavailable) {
      svg.append("text")
        .attr("x", width / 2)
        .attr("y", height / 2)
        .attr("text-anchor", "middle")
        .attr("class", "placeholder-text")
        .text("Connections are temporarily unavailable");
      return;
    }

    if (graphData.nodes.length === 0) {
      svg.append("text")
        .attr("x", width / 2)
        .attr("y", height / 2)
        .attr("text-anchor", "middle")
        .attr("class", "placeholder-text")
        .text(
          graphSearch
            ? `No graph pages match “${graphSearch.query}”`
            : "No notes yet",
        );
      return;
    }

    const g = svg.append("g");
    let transform = zoomIdentity;
    let hoveredId = null;
    let keyboardId = null;
    let labelPointerActive = false;
    let highlightedIds = new Set();
    let previousLabelIds = new Set();
    svg.on("pointermove.graph-labels", (event) => {
      if (!labelPointerActive || event.target.closest("text.label")) return;
      labelPointerActive = false;
      refreshGraphFocusHighlight();
    }).on("pointerleave.graph-labels", () => {
      labelPointerActive = false;
    });
    const zoomBehavior = zoom()
      .scaleExtent([0.01, 4])
      .on("start", (event) => {
        if (event.sourceEvent) graphAutoFitPending = false;
      })
      .on("zoom", (event) => {
        transform = event.transform;
        g.attr("transform", event.transform);
        updateGraphLabels(true);
        tooltip.classed("hidden", true);
      });
    svg.property("__zoom", zoomIdentity);
    svg.call(zoomBehavior);
    // Double-click belongs to page navigation and focus, rather than zoom.
    svg.on("dblclick.zoom", null);

    const link = g.append("g")
      .attr("class", "links")
      .selectAll("line")
      .data(graphData.links)
      .join("line")
      .attr("class", (d) => `link link-${d.kind}`)
      .attr("stroke", (d) => d.display.stroke)
      .attr("stroke-width", (d) => d.display.strokeWidth)
      .attr("stroke-opacity", (d) => d.display.strokeOpacity);

    const nodeConnectivity = new Map(graphData.nodes.map((datum) => [datum.id, datum.display]));
    const visibleNeighbours = new Map(graphData.nodes.map((datum) =>
      [datum.id, new Set([datum.id, ...datum.visibleNeighbours.map((neighbour) => neighbour.id)])]
    ));

    function nodeRadius(d) {
      return nodeConnectivity.get(d.id)?.radius ?? 6;
    }

    function focusPage(event, datum) {
      event.stopPropagation();
      if (event.detail > 1) return;
      stopForInteraction();
      setGraphFocus(datum.id);
    }

    function openPage(event, datum) {
      event.preventDefault();
      event.stopPropagation();
      stopForInteraction();
      void openNote(datum.id);
    }

    const halo = g.append("g")
      .attr("class", "node-halos")
      .attr("aria-hidden", "true")
      .selectAll("circle")
      .data(
        graphData.nodes.filter((datum) =>
          (nodeConnectivity.get(datum.id)?.suggestedConnections ?? 0) > 0
        ),
      )
      .join("circle")
      .attr("class", "node-halo")
      .attr("r", (datum) => nodeConnectivity.get(datum.id).haloRadius)
      .attr(
        "stroke-opacity",
        (datum) => nodeConnectivity.get(datum.id).haloOpacity,
      );

    const node = g.append("g")
      .selectAll("circle")
      .data(graphData.nodes)
      .join("circle")
      .attr("class", "node")
      .classed(
        "is-search-match",
        (datum) => graphSearch?.matchedIds.has(datum.id) ?? false,
      )
      .attr("r", nodeRadius)
      .attr("role", "button")
      .attr("tabindex", 0)
      .attr(
        "aria-label",
        (d) => {
          const connectivity = nodeConnectivity.get(d.id);
          return `Focus ${d.title}, ${connectivity.reviewedConnections} reviewed ` +
            `${
              connectivity.reviewedConnections === 1
                ? "connection"
                : "connections"
            }, ${connectivity.suggestedConnections} semantic ` +
            `${
              connectivity.suggestedConnections === 1
                ? "suggestion"
                : "suggestions"
            }${
              graphSearch?.matchedIds.has(d.id) ? " (direct search result)" : ""
            }. Press Enter to open the wiki page; Space to focus connections.`;
        },
      )
      .style("cursor", "pointer")
      .on("click", focusPage)
      .on("dblclick", openPage)
      .on("keydown", (event, d) => {
        if (event.key !== "Enter" && event.key !== " ") return;
        event.preventDefault();
        stopForInteraction();
        if (event.key === "Enter") void openNote(d.id);
        else setGraphFocus(d.id);
      })
      .on("focus", (event, d) => {
        stopForInteraction();
        keyboardId = d.id;
        // Panning on pointer focus moves the node between a double-click's clicks.
        if (event.currentTarget.matches(":focus-visible")) revealGraphNode(d.id);
        refreshGraphFocusHighlight();
        showGraphTooltip(event, d);
      })
      .on("blur", () => {
        keyboardId = null;
        refreshGraphFocusHighlight();
        tooltip.classed("hidden", true);
      })
      .on("mouseover", (event, d) => {
        hoveredId = d.id;
        refreshGraphFocusHighlight();
        showGraphTooltip(event, d);
      })
      .on("mousemove", showGraphTooltip)
      .on("mouseout", () => {
        hoveredId = null;
        refreshGraphFocusHighlight();
        tooltip.classed("hidden", true);
      });

    // Titles live outside the zoomed layer so their font stays readable in pixels.
    const label = svg.append("g")
      .attr("class", "graph-labels")
      .attr("aria-hidden", "true")
      .selectAll("text")
      .data(graphData.nodes)
      .join("text")
      .attr("class", "label")
      .classed(
        "is-search-match",
        (datum) => graphSearch?.matchedIds.has(datum.id) ?? false,
      )
      .on("mousedown", (event) => {
        event.preventDefault();
        event.stopPropagation();
        stopForInteraction();
        // Focusing changes label priority; keep the hit target between clicks.
        labelPointerActive = true;
      })
      .on("click", focusPage)
      .on("dblclick", openPage)
      .on("mouseover", showGraphTooltip)
      .on("mousemove", showGraphTooltip)
      .on("mouseleave", () => {
        tooltip.classed("hidden", true);
      });

    const measurement = document.createElement("canvas").getContext("2d");
    measurement.font = `500 13px ${getComputedStyle(graphElement).fontFamily}`;
    const measure = (text) => measurement.measureText(text).width;
    const labelMetrics = new Map();
    let measuredWidth = 0;

    function updateGraphLabels(geometryChanged = false) {
      if (geometryChanged) labelPointerActive = false;
      if (labelPointerActive) return;
      const viewport = graphElement.viewBox.baseVal;
      const maxWidth = Math.min(180, viewport.width - 24);
      if (measuredWidth !== maxWidth) {
        measuredWidth = maxWidth;
        label.each(function (datum) {
          const lines = graphLabelLines(datum.title, measure, maxWidth);
          labelMetrics.set(datum.id, {
            width: Math.max(1, ...lines.map(measure)),
            height: Math.max(16, lines.length * 16),
          });
          select(this).selectAll("tspan").data(lines).join("tspan")
            .text((line) => line).attr(
              "dy",
              (_line, index) => index === 0 ? 0 : 16,
            );
        });
      }
      const activeId = hoveredId ?? keyboardId;
      const placements = graphLabelLayout(
        graphData.nodes.map((datum) => ({
          id: datum.id,
          x: transform.applyX(datum.x),
          y: transform.applyY(datum.y),
          radius:
            (nodeConnectivity.get(datum.id)?.haloRadius ?? nodeRadius(datum)) *
            transform.k,
          ...labelMetrics.get(datum.id),
          priority: datum.id === activeId
            ? 0
            : datum.id === getFocusId()
            ? 1
            : graphSearch?.matchedIds.has(datum.id)
            ? 2
            : highlightedIds.has(datum.id)
            ? 3
            : 4,
          degree: nodeConnectivity.get(datum.id)?.reviewedConnections ?? 0,
        })),
        viewport.width,
        viewport.height,
        {
          previousIds: previousLabelIds,
          // Retain the configured threshold as a density change, never a blank map.
          padding: transform.k > getConfig().labelZoomThreshold ? 4 : 10,
        },
      );
      previousLabelIds = new Set(placements.keys());
      label.each(function (datum) {
        const box = placements.get(datum.id);
        const text = select(this).style("display", box ? null : "none");
        if (!box) return;
        text.attr("x", box.x).attr("y", box.y + 12);
        text.selectAll("tspan").attr("x", box.x);
      });
    }

    function showGraphTooltip(event, datum) {
      tooltip.classed("hidden", false).text(datum.title);
      const rect = event.currentTarget?.getBoundingClientRect();
      const box = tooltip.node().getBoundingClientRect();
      const x = event.clientX ?? rect?.right ?? 0;
      const y = event.clientY ?? rect?.bottom ?? 0;
      tooltip.style(
        "left",
        `${Math.max(8, Math.min(innerWidth - box.width - 8, x + 12))}px`,
      )
        .style(
          "top",
          `${Math.max(8, Math.min(innerHeight - box.height - 8, y + 12))}px`,
        );
    }

    revealGraphNode = (id) => {
      const datum = graphData.nodes.find((item) => item.id === id);
      if (!datum || !Number.isFinite(datum.x) || !Number.isFinite(datum.y)) {
        return;
      }
      const viewport = graphElement.viewBox.baseVal;
      const x = transform.applyX(datum.x), y = transform.applyY(datum.y);
      const margin = Math.min(40, viewport.width / 4, viewport.height / 4);
      if (
        x >= margin && x <= viewport.width - margin && y >= margin &&
        y <= viewport.height - margin
      ) return;
      svg.call(
        zoomBehavior.transform,
        zoomIdentity
          .translate(
            viewport.width / 2 - datum.x * transform.k,
            viewport.height / 2 - datum.y * transform.k,
          )
          .scale(transform.k),
      );
    };
    refreshGraphPositions = updateGraphPositions;

    function endpointId(endpoint) {
      return endpoint && typeof endpoint === "object" ? endpoint.id : endpoint;
    }

    function highlightNeighbourhood(hoveredId) {
      const connectedIds = visibleNeighbours.get(hoveredId) ?? new Set();
      highlightedIds = connectedIds;

      link
        .classed(
          "is-highlighted",
          (edge) =>
            endpointId(edge.source) === hoveredId ||
            endpointId(edge.target) === hoveredId,
        )
        .classed("is-muted", (edge) =>
          endpointId(edge.source) !== hoveredId &&
          endpointId(edge.target) !== hoveredId);
      node
        .classed(
          "is-focused",
          (datum) => datum.id === hoveredId || datum.id === getFocusId(),
        )
        .classed(
          "is-connected",
          (datum) => datum.id !== hoveredId && connectedIds.has(datum.id),
        )
        .classed(
          "is-muted",
          (datum) => !connectedIds.has(datum.id) && datum.id !== getFocusId(),
        );
      halo.classed(
        "is-muted",
        (datum) => !connectedIds.has(datum.id) && datum.id !== getFocusId(),
      );
      label
        .classed(
          "is-highlighted",
          (datum) => connectedIds.has(datum.id) || datum.id === getFocusId(),
        )
        .classed(
          "is-muted",
          (datum) => !connectedIds.has(datum.id) && datum.id !== getFocusId(),
        );
    }

    function clearNeighbourhoodHighlight() {
      highlightedIds = new Set();
      link.classed("is-highlighted is-muted", false);
      node.classed("is-focused is-connected is-muted", false);
      halo.classed("is-muted", false);
      label.classed("is-highlighted is-muted", false);
    }

    refreshGraphFocusHighlight = () => {
      const activeId = hoveredId ?? keyboardId ?? getFocusId();
      if (activeId === null) clearNeighbourhoodHighlight();
      else highlightNeighbourhood(activeId);
      updateGraphLabels();
    };
    refreshGraphFocusHighlight();

    node.call(
      drag()
        .clickDistance(5)
        .on("start", (event, d) => {
          stopForInteraction();
          const startX = event.x;
          const startY = event.y;
          let moved = false;
          event.on("drag", (event) => {
            if (!moved) {
              const distance = Math.hypot(
                event.x - startX,
                event.y - startY,
              ) * transform.k;
              if (distance <= 5) return;
              moved = true;
              graphElement.setAttribute("aria-busy", "true");
              simulation.alphaTarget(0.3).restart();
            }
            d.fx = event.x;
            d.fy = event.y;
          }).on("end", (event) => {
            if (!moved) return;
            if (!event.active) simulation.alphaTarget(0);
            d.fx = null;
            d.fy = null;
          });
        }),
    );

    function updateGraphPositions() {
      link
        .attr("x1", (d) => d.source.x)
        .attr("y1", (d) => d.source.y)
        .attr("x2", (d) => d.target.x)
        .attr("y2", (d) => d.target.y);
      node
        .attr("cx", (d) => d.x)
        .attr("cy", (d) => d.y);
      halo
        .attr("cx", (d) => d.x)
        .attr("cy", (d) => d.y);
      // Follow the expanding layout until it settles or the user takes over.
      // Fitting only at the end lets nodes leave the viewport during startup.
      if (graphAutoFitPending) fitGraphToViewport();
      // A focus response can resize the view between the two label clicks.
      else updateGraphLabels();
    }

    fitGraphToViewport = () => {
      if (graphData.nodes.length === 0) return;
      const viewport = graphElement.viewBox.baseVal;
      const transform = graphFitTransform(
        graphData.nodes,
        viewport.width,
        viewport.height,
      );
      svg.call(
        zoomBehavior.transform,
        zoomIdentity.translate(transform.x, transform.y).scale(transform.k),
      );
    };

    function fitSettledGraph() {
      if (!graphAutoFitPending) return;
      graphAutoFitPending = false;
      fitGraphToViewport();
    }

    graphElement.setAttribute("aria-busy", "true");
    simulation = forceSimulation(graphData.nodes)
      .randomSource(seededGraphRandom())
      .alphaDecay(0.085)
      .force(
        "link",
        forceLink(graphData.links)
          .id((d) => d.id)
          .distance((edge) => edge.display.distance)
          .strength((edge) => edge.display.strength),
      )
      .force("charge", forceManyBody().strength(-170))
      .force(
        "collision",
        forceCollide().radius((datum) =>
          (nodeConnectivity.get(datum.id)?.haloRadius ?? nodeRadius(datum)) + 4
        ).iterations(2),
      )
      .force("center", forceCenter(width / 2, height / 2))
      .on("tick", updateGraphPositions)
      .on("end", () => {
        graphElement.setAttribute("aria-busy", "false");
        fitSettledGraph();
      });

    // Paint the full settling motion in roughly 78 frames (about 1.3 seconds
    // at 60 Hz). Clicking freezes the target; only a real drag reheats it.
    updateGraphPositions();

    if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
      simulation.stop();
      let remainingTicks = 180;
      const settleBatch = () => {
        if (generationAtRender !== generation) return;
        const batchSize = Math.min(24, remainingTicks);
        for (let tick = 0; tick < batchSize; tick += 1) simulation.tick();
        remainingTicks -= batchSize;
        if (remainingTicks > 0 && simulation.alpha() > simulation.alphaMin()) {
          requestAnimationFrame(settleBatch);
        } else {
          updateGraphPositions();
          graphElement.setAttribute("aria-busy", "false");
          fitSettledGraph();
        }
      };
      requestAnimationFrame(settleBatch);
    }
  }


  return {
    render, resize, stop,
    setAutoFit(value) { graphAutoFitPending = value; },
    fit() { graphAutoFitPending = false; fitGraphToViewport(); },
    refreshFocus() { refreshGraphFocusHighlight(); },
    reveal(id) { revealGraphNode(id); },
    focus(id) {
      select(graphElement).selectAll("circle.node")
        .filter((datum) => datum.id === id).node()?.focus({ preventScroll: true });
    },
  };
}
