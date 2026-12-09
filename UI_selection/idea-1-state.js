/* Shared demo state for the Idea 1 console. No backend calls. */
window.Idea1State = (function () {
  const KEY = "maas-idea1-demo";

  function load() {
    try {
      const raw = localStorage.getItem(KEY);
      if (!raw) return DemoFlow.blank();
      const parsed = JSON.parse(raw);
      return parsed && typeof parsed === "object" ? parsed : DemoFlow.blank();
    } catch (err) {
      return DemoFlow.blank();
    }
  }

  function save(state) {
    localStorage.setItem(KEY, JSON.stringify(state));
  }

  function reset() {
    localStorage.removeItem(KEY);
    return DemoFlow.blank();
  }

  function executionReady(state) {
    return state.created && (state.stages.migration_execution !== "NOT_STARTED" || state.provisioned || (state.pending && state.pending.kind === "ACTION"));
  }

  return { load, save, reset, executionReady };
})();
