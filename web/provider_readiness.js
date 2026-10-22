const MODES = new Set(["local", "remote"]);
const PHASES = new Set(["configured", "checking", "ready", "unavailable"]);

export function providerPresentation(state = {}) {
  const mode = MODES.has(state.mode) ? state.mode : "unknown";
  const phase = PHASES.has(state.phase) ? state.phase : "checking";
  const location = mode === "local"
    ? "Local AI"
    : mode === "remote"
    ? "Remote AI"
    : "AI provider";

  if (phase === "ready") {
    const semanticReady = state.semanticIndex?.complete === true;
    return {
      badgeMode: mode,
      text: `${location} · ready`,
      description: semanticReady
        ? "AI synthesis and semantic search are available. Wiki answers still require review."
        : "AI synthesis is available. Semantic search needs the local semantic index to be rebuilt or resumed.",
    };
  }
  if (phase === "unavailable") {
    return {
      badgeMode: "unavailable",
      text: "Knowledge-only · AI unavailable",
      description:
        "Existing wiki pages, evidence, review queues, and keyword search remain available.",
    };
  }
  if (phase === "configured") {
    return {
      badgeMode: "checking",
      text: `${location} · configured`,
      description:
        "Provider settings are configured but availability is not verified.",
    };
  }
  return {
    badgeMode: "checking",
    text: `${location} · checking`,
    description: "Checking configured model availability in the background.",
  };
}

export function providerCapabilities(phase, semanticIndex) {
  const modelActions = phase === "ready";
  const semanticSearch = modelActions && semanticIndex?.complete === true;
  return {
    modelActions,
    semanticSearch,
    searchMode: semanticSearch ? "semantic" : "keyword",
  };
}

export function searchAvailabilityPresentation(state = {}) {
  const phase = PHASES.has(state.phase) ? state.phase : "checking";
  const mode = MODES.has(state.mode) ? state.mode : "unknown";
  const semanticIndex = state.semanticIndex ?? {};
  const embedded = Number.isSafeInteger(semanticIndex.embedded)
    ? Math.max(0, semanticIndex.embedded)
    : 0;
  const total = Number.isSafeInteger(semanticIndex.total)
    ? Math.max(0, semanticIndex.total)
    : 0;

  if (phase === "ready" && semanticIndex.complete === true) {
    const coverage = total > 0 ? ` All ${total} wiki pages are indexed.` : "";
    const provider = mode === "remote"
      ? "Queries are sent to your configured remote embedding provider."
      : "Queries use your configured local embedding provider.";
    return {
      mode: "semantic",
      title: "Semantic search active",
      detail: `${coverage} ${provider}`.trim(),
      actionLabel: null,
    };
  }

  if (phase === "ready") {
    const progress = total > 0
      ? ` ${embedded} of ${total} wiki pages are indexed.`
      : " The semantic index has not been built for this embedding model.";
    return {
      mode: "keyword",
      title: "Keyword search active",
      detail:
        `AI is ready, but the semantic index is incomplete.${progress} Searches stay on-device until indexing finishes.`,
      actionLabel: embedded > 0
        ? "Resume semantic index"
        : "Build semantic index",
    };
  }

  if (phase === "unavailable") {
    return {
      mode: "keyword",
      title: "Keyword search active",
      detail: "AI is unavailable, so searches use the on-device keyword index.",
      actionLabel: null,
    };
  }

  return {
    mode: "keyword",
    title: "Checking semantic search",
    detail:
      "Checking the AI provider and semantic index. Keyword search remains available on-device.",
    actionLabel: null,
  };
}

export function providerEmptyState(phase) {
  return phase === "ready"
    ? { action: "add-source", label: "Add your first source" }
    : { action: "configure-provider", label: "Configure AI provider" };
}

export function nextActionPresentation(
  state,
  appliedSources,
  explored,
  pendingReviews = 0,
) {
  if (pendingReviews > 0) {
    return {
      title: "Source changes are waiting for review",
      detail: "Read the proposed pages and archived evidence. Include or exclude every change before applying any of them.",
      action: "review",
      label: "Review proposed changes",
    };
  }
  if (state.phase !== "ready") {
    const missing = [
      ...(state.readiness?.chat?.missingModels ?? []),
      ...(state.readiness?.embedding?.missingModels ?? []),
    ];
    const detail = state.phase === "checking"
      ? "Checking whether the selected AI can prepare proposed wiki changes."
      : state.mode === "remote"
      ? "The selected remote AI is unavailable. Check its connection and models in AI provider settings."
      : missing.length
      ? `Local AI needs ${missing.map((model) => `ollama pull ${model}`).join(" and ")}. Run the command, then check AI again.`
      : "Install Ollama if needed, start it, then use the local AI defaults and test the connection.";
    return {
      title: state.phase === "checking" ? "Checking AI readiness" : "AI is not ready",
      detail,
      action: "provider",
      label: state.mode === "remote" ? "Check AI provider" : "Set up local AI",
    };
  }
  if (!Number.isSafeInteger(appliedSources)) return null;
  if (appliedSources === 0) {
    return {
      title: "Start your wiki",
      detail: "Add a PDF, Markdown or text file, pasted text, or a YouTube recording. You will review proposed changes before they enter the wiki.",
      action: "source",
      label: "Add your first source",
    };
  }
  if (appliedSources === 1) {
    return {
      title: "Your first source is in the wiki",
      detail: "A second source lets Synthesis look for connections between their pages.",
      action: "source",
      label: "Add another source to look for connections",
    };
  }
  if (appliedSources === 2 && !explored) {
    return {
      title: "Two sources are in the wiki",
      detail: "Explore reviewed links, similarity suggestions, and relationship proposals. Only your review can confirm a proposal.",
      action: "connections",
      label: "Explore possible connections",
    };
  }
  return null;
}

export function ollamaPreset(dimensions = 768) {
  const embeddingDimensions = Number.isSafeInteger(dimensions) &&
      dimensions >= 64
    ? dimensions
    : 768;
  return {
    displayName: "Local Ollama",
    llmApiBase: "http://localhost:11434/v1",
    llmModel: "qwen3.6:27b",
    embeddingApiBase: "http://localhost:11434/v1",
    embeddingModel: "nomic-embed-text-v2-moe:latest",
    embeddingDimensions,
  };
}
