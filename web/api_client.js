export function createApiClient({ onMutation }) {
  const operationFeedback = document.getElementById("operation-feedback");
  const operationFeedbackLabel = document.getElementById(
    "operation-feedback-label",
  );
  const activeOperations = new Map();
  const activeStatusOperations = new WeakMap();

  function renderOperationFeedback() {
    const operations = [...activeOperations.values()];
    const current =
      [...operations].reverse().find((operation) => operation.specific) ??
        operations.at(-1);
    operationFeedback.classList.toggle("hidden", !current);
    operationFeedback.setAttribute("aria-busy", String(Boolean(current)));
    if (current) operationFeedbackLabel.textContent = current.message;
  }

  function beginOperation(message, status) {
    const token = Symbol("operation");
    activeOperations.set(token, {
      message: message ?? "Synthesis is working…",
      specific: Boolean(message),
    });
    if (status) {
      const count = (activeStatusOperations.get(status) ?? 0) + 1;
      activeStatusOperations.set(status, count);
      status.classList.add("operation-active");
      status.setAttribute("aria-busy", "true");
    }
    renderOperationFeedback();

    return () => {
      activeOperations.delete(token);
      if (status) {
        const count = Math.max(
          0,
          (activeStatusOperations.get(status) ?? 1) - 1,
        );
        if (count === 0) {
          activeStatusOperations.delete(status);
          status.classList.remove("operation-active");
          status.setAttribute("aria-busy", "false");
        } else activeStatusOperations.set(status, count);
      }
      renderOperationFeedback();
    };
  }

  async function api(path, opts = {}) {
    const { progress, refreshUsage = true, ...fetchOptions } = opts;
    const finishOperation = progress === false ? () => {} : beginOperation(
      progress?.message,
      progress?.status,
    );
    try {
      const res = await fetch(`/api/${path}`, {
        headers: { "Content-Type": "application/json" },
        ...fetchOptions,
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        const error = new Error(data.error || `Request failed (${res.status})`);
        error.code = data.code;
        error.status = res.status;
        error.data = data;
        throw error;
      }
      if (refreshUsage && fetchOptions.method === "POST") void onMutation();
      return data;
    } finally {
      finishOperation();
    }
  }

  async function consumeSse(response, onEvent) {
    try {
      if (!response.ok) {
        const error = await response.json().catch(() => ({}));
        throw new Error(error.error || `Request failed (${response.status})`);
      }
      if (!response.body) throw new Error("No response stream");

      const reader = response.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      let completed = false;
      const consumeBlock = async (block) => {
        const line = block.split("\n").find((line) => line.startsWith("data: "));
        if (!line) return;
        const event = JSON.parse(line.slice(6));
        await onEvent(event);
        if (event.stage === "done") completed = true;
      };

      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const blocks = buffer.split("\n\n");
        buffer = blocks.pop() ?? "";
        for (const block of blocks) await consumeBlock(block);
      }
      buffer += decoder.decode();
      if (buffer.trim()) await consumeBlock(buffer);
      if (!completed) {
        const error = new Error(
          "The response ended before completion. Check the current state before retrying.",
        );
        error.code = "INCOMPLETE_STREAM";
        throw error;
      }
    } finally {
      void onMutation();
    }
  }

  return { api, beginOperation, consumeSse };
}
