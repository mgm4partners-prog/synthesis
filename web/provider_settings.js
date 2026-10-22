import { ollamaPreset, nextActionPresentation } from "./provider_readiness.js";
import { providerUsagePresentation } from "./provider_usage.js";

export function createProviderSettings({
  api, beginOperation, showModalDialog, closeModalDialog, bindModalDismissal,
  getProviderState, getAppliedSourceCount, renderProviderState, refreshProviderMode,
}) {
  const providerModal = document.getElementById("provider-modal");
  const providerForm = document.getElementById("provider-form");
  const providerSave = document.getElementById("provider-save");
  const providerStatus = document.getElementById("provider-status");
  const providerOllama = document.getElementById("provider-ollama");
  const providerAdvanced = document.getElementById("provider-advanced");
  const providerDiagnose = document.getElementById("provider-diagnose");
  const providerDiagnostics = document.getElementById("provider-diagnostics");
  const providerDiagnosticsSummary = document.getElementById(
    "provider-diagnostics-summary",
  );
  const providerDiagnosticsModels = document.getElementById(
    "provider-diagnostics-models",
  );
  const llmKeyInput = document.getElementById("provider-llm-key");
  const embeddingKeyInput = document.getElementById("provider-embed-key");
  let vaultEmbeddingDimensions = 768;
  const providerUsageWarning = document.getElementById(
    "provider-usage-warning",
  );
  const providerUsageWarningText = document.getElementById(
    "provider-usage-warning-text",
  );

  async function refreshProviderUsage() {
    try {
      const response = await fetch("/api/provider/usage");
      if (!response.ok) return;
      const data = await response.json();
      const presentation = providerUsagePresentation(data.usage);
      providerUsageWarningText.textContent = presentation.text;
      providerUsageWarning.classList.toggle("hidden", presentation.hidden);
    } catch {
      // Usage accounting must never interrupt local knowledge work.
    }
  }

  function setProviderBusy(busy) {
    for (const control of providerForm.elements) control.disabled = busy;
    providerSave.textContent = busy ? "Testing..." : "Test and save AI settings";
    providerOllama.disabled = busy;
    providerDiagnose.disabled = busy;
  }

  function updateKeyHint(id, stored) {
    document.getElementById(id).textContent = stored
      ? "A key is stored. Leave blank to keep it."
      : "Required for first-time setup.";
  }

  function populateProviderForm(data) {
    if (Number.isSafeInteger(data.embeddingDimensions)) {
      vaultEmbeddingDimensions = data.embeddingDimensions;
    }
    const profile = data.profile;
    if (profile) {
      providerForm.elements.displayName.value = profile.displayName;
      providerForm.elements.llmApiBase.value = profile.llm.apiBase;
      providerForm.elements.llmModel.value = profile.llm.model;
      providerForm.elements.embeddingApiBase.value = profile.embedding.apiBase;
      providerForm.elements.embeddingModel.value = profile.embedding.model;
      providerForm.elements.embeddingDimensions.value = profile.embedding
        .dimensions;
    } else if (Number.isSafeInteger(data.embeddingDimensions)) {
      providerForm.elements.embeddingDimensions.value = data.embeddingDimensions;
    }
    if (data.source === "environment") {
      document.getElementById("provider-llm-key-hint").textContent =
        "Using the active environment/default value.";
      document.getElementById("provider-embed-key-hint").textContent =
        "Using the active environment/default value.";
    } else {
      updateKeyHint("provider-llm-key-hint", data.llmKeyStored);
      updateKeyHint("provider-embed-key-hint", data.embeddingKeyStored);
    }
  }

  async function openProviderModal(returnTarget) {
    showModalDialog(
      providerModal,
      undefined,
      returnTarget instanceof HTMLElement ? returnTarget : undefined,
    );
    providerStatus.textContent = "Loading provider settings...";
    setProviderBusy(true);
    const finishOperation = beginOperation(
      "Loading AI provider settings…",
      providerStatus,
    );
    try {
      const data = await api("provider");
      populateProviderForm(data);
      if (!data.profile && data.mode === "local") useOllamaPreset();
      providerAdvanced.open = data.mode === "remote";
      providerStatus.textContent = getProviderState().phase === "unavailable"
        ? nextActionPresentation(getProviderState(), getAppliedSourceCount(), false).detail
        : data.source === "environment"
        ? data.mode === "local"
          ? "Local defaults are filled in. Start Ollama, then test and save the AI settings."
          : "A remote AI provider is selected in the environment. Open Advanced provider settings to change it."
        : data.configured
        ? "Provider is configured."
        : "Complete the profile and test both connections.";
    } catch (error) {
      providerStatus.textContent = error.message;
    } finally {
      finishOperation();
      setProviderBusy(false);
    }
  }

  function useOllamaPreset() {
    const preset = ollamaPreset(vaultEmbeddingDimensions);
    providerForm.elements.displayName.value = preset.displayName;
    providerForm.elements.llmApiBase.value = preset.llmApiBase;
    providerForm.elements.llmModel.value = preset.llmModel;
    providerForm.elements.embeddingApiBase.value = preset.embeddingApiBase;
    providerForm.elements.embeddingModel.value = preset.embeddingModel;
    providerForm.elements.embeddingDimensions.value = preset
      .embeddingDimensions;
    llmKeyInput.value = "ollama";
    embeddingKeyInput.value = "ollama";
    providerStatus.textContent =
      "Local defaults are ready. Start Ollama, then select Test and save AI settings.";
    providerAdvanced.open = false;
  }

  function renderProviderDiagnostics(diagnostics) {
    providerDiagnosticsModels.replaceChildren();
    const mode = diagnostics.mode === "local" ? "Local" : "Remote";
    const chatLatency = diagnostics.chat.probe?.latencyMs;
    const embeddingLatency = diagnostics.embedding.probe?.latencyMs;
    providerDiagnosticsSummary.textContent = diagnostics.ready
      ? `${mode} provider is ready · chat ${chatLatency} ms · embeddings ${embeddingLatency} ms.`
      : `${mode} provider is reachable but is not compatible yet.`;
    for (
      const [kind, group] of [
        ["chat", diagnostics.chat],
        ["embedding", diagnostics.embedding],
      ]
    ) {
      for (const model of group.missingModels) {
        const item = document.createElement("li");
        item.textContent = diagnostics.mode === "local"
          ? `ollama pull ${model}`
          : `Missing ${kind} model: ${model}`;
        providerDiagnosticsModels.appendChild(item);
      }
    }

    if (diagnostics.chat.probe?.attempted) {
      const item = document.createElement("li");
      item.textContent = diagnostics.chat.probe.ok
        ? `Chat JSON check passed in ${chatLatency} ms.`
        : `Chat JSON check failed: ${diagnostics.chat.probe.error}`;
      providerDiagnosticsModels.appendChild(item);
    }
    if (diagnostics.embedding.probe?.attempted) {
      const item = document.createElement("li");
      item.textContent = diagnostics.embedding.probe.ok
        ? `Embedding check passed in ${embeddingLatency} ms · ${diagnostics.embedding.actualDimensions} dimensions.`
        : `Embedding check failed: ${diagnostics.embedding.probe.error}`;
      providerDiagnosticsModels.appendChild(item);
    }
    providerDiagnostics.classList.remove("hidden");
  }

  async function diagnoseActiveProvider() {
    setProviderBusy(true);
    providerStatus.textContent =
      "Checking models and running live compatibility checks. Cold models may take a moment...";
    providerDiagnostics.classList.add("hidden");
    const finishOperation = beginOperation(
      "Diagnosing the active AI provider…",
      providerStatus,
    );
    try {
      const data = await api("provider/diagnose", {
        method: "POST",
        body: "{}",
      });
      renderProviderDiagnostics(data.diagnostics);
      renderProviderState({
        phase: data.diagnostics.ready ? "ready" : "unavailable",
        mode: data.diagnostics.mode,
      });
      providerStatus.textContent = data.diagnostics.ready
        ? "Provider diagnostics passed."
        : "Resolve the listed model or compatibility issue, then diagnose again.";
    } catch (error) {
      renderProviderState({ phase: "unavailable" });
      providerStatus.textContent = error.message;
    } finally {
      finishOperation();
      setProviderBusy(false);
    }
  }

  function closeProviderModal() {
    closeModalDialog(providerModal);
    llmKeyInput.value = "";
    embeddingKeyInput.value = "";
  }

  async function saveProvider(event) {
    event.preventDefault();
    if (!providerForm.checkValidity()) {
      providerAdvanced.open = true;
      providerForm.reportValidity();
      return;
    }
    const fields = new FormData(providerForm);
    setProviderBusy(true);
    providerStatus.textContent = "Testing chat and embedding connections...";
    const finishOperation = beginOperation(
      "Testing and saving the AI provider…",
      providerStatus,
    );
    try {
      const data = await api("provider", {
        method: "POST",
        body: JSON.stringify({
          profile: {
            id: "default",
            displayName: fields.get("displayName"),
            llm: {
              apiBase: fields.get("llmApiBase"),
              model: fields.get("llmModel"),
            },
            embedding: {
              apiBase: fields.get("embeddingApiBase"),
              model: fields.get("embeddingModel"),
              dimensions: Number(fields.get("embeddingDimensions")),
            },
          },
          llmApiKey: fields.get("llmApiKey"),
          embeddingApiKey: fields.get("embeddingApiKey"),
        }),
      });
      populateProviderForm(data);
      await refreshProviderMode();
      providerStatus.textContent = "Provider tested and saved.";
    } catch (error) {
      providerStatus.textContent = error.message;
    } finally {
      finishOperation();
      llmKeyInput.value = "";
      embeddingKeyInput.value = "";
      setProviderBusy(false);
    }
  }

  document.getElementById("provider-open-btn").addEventListener(
    "click",
    openProviderModal,
  );
  document.getElementById("provider-mode").addEventListener("click", openProviderModal);
  document.getElementById("provider-close").addEventListener(
    "click",
    closeProviderModal,
  );
  bindModalDismissal(providerModal, closeProviderModal);
  providerForm.addEventListener("submit", saveProvider);
  providerOllama.addEventListener("click", useOllamaPreset);
  providerDiagnose.addEventListener("click", diagnoseActiveProvider);
  return { open: openProviderModal, refreshUsage: refreshProviderUsage };
}
