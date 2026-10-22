import { graphFitTransform, graphLabelLayout, graphLabelLines,
  seededGraphRandom } from "./graph_layout.js";

const { forceCenter, forceCollide, forceLink, forceManyBody, forceSimulation,
  select, drag, zoom, zoomIdentity } = globalThis.d3;

// D3 owns screen geometry and interaction; callers supply graph data and focus.
export function createGraphRenderer({
  graphElement, getConfig, getFocusId, setGraphFocus, clearGraphFocus,
  renderGraphPageList,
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
  }

  function resize() {
    const width = Math.max(graphElement.clientWidth, 1);
    const height = Math.max(graphElement.clientHeight, 1);
    select(graphElement).attr("viewBox", `0 0 ${width} ${height}`);
    if (simulation) {
      simulation.force("center", forceCenter(width / 2, height / 2)).alpha(0.12);
      if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
        simulation.stop().tick();
      } else simulation.restart();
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
    renderGraphPageList();
    svg.on("click.graph-focus", (event) => {
      if (event.target === svg.node()) clearGraphFocus();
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
    let highlightedIds = new Set();
    let previousLabelIds = new Set();
    const zoomBehavior = zoom()
      .scaleExtent([0.01, 4])
      .on("start", (event) => {
        if (event.sourceEvent) graphAutoFitPending = false;
      })
      .on("zoom", (event) => {
        transform = event.transform;
        g.attr("transform", event.transform);
        updateGraphLabels();
        tooltip.classed("hidden", true);
      });
    svg.property("__zoom", zoomIdentity);
    svg.call(zoomBehavior);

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
            }`;
        },
      )
      .style("cursor", "pointer")
      .on("click", (event, d) => {
        event.stopPropagation();
        graphAutoFitPending = false;
        setGraphFocus(d.id);
      })
      .on("keydown", (event, d) => {
        if (event.key !== "Enter" && event.key !== " ") return;
        event.preventDefault();
        graphAutoFitPending = false;
        setGraphFocus(d.id);
      })
      .on("focus", (event, d) => {
        graphAutoFitPending = false;
        keyboardId = d.id;
        revealGraphNode(d.id);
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
      .style("pointer-events", "none");

    const measurement = document.createElement("canvas").getContext("2d");
    measurement.font = `500 13px ${getComputedStyle(graphElement).fontFamily}`;
    const measure = (text) => measurement.measureText(text).width;
    const labelMetrics = new Map();
    let measuredWidth = 0;

    function updateGraphLabels() {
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
      if (
        x >= 40 && x <= viewport.width - 40 && y >= 40 &&
        y <= viewport.height - 40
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
        .on("start", (event, d) => {
          graphAutoFitPending = false;
          if (!event.active) simulation.alphaTarget(0.3).restart();
          d.fx = d.x;
          d.fy = d.y;
        })
        .on("drag", (event, d) => {
          d.fx = event.x;
          d.fy = event.y;
        })
        .on("end", (event, d) => {
          if (!event.active) simulation.alphaTarget(0);
          d.fx = null;
          d.fy = null;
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
      updateGraphLabels();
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

    simulation = forceSimulation(graphData.nodes)
      .randomSource(seededGraphRandom())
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
      .on("end", fitSettledGraph);

    if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
      simulation.stop();
      let remainingTicks = 180;
      const settleBatch = () => {
        if (generationAtRender !== generation) return;
        const batchSize = Math.min(24, remainingTicks);
        for (let tick = 0; tick < batchSize; tick += 1) simulation.tick();
        remainingTicks -= batchSize;
        updateGraphPositions();
        if (remainingTicks > 0 && simulation.alpha() > simulation.alphaMin()) {
          requestAnimationFrame(settleBatch);
        } else {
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
  };
}
