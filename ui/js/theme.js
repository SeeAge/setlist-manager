// Light/dark theme of the tools. The stage is always black (css: html.on-stage) and is not affected.
// Choice per device in localStorage: 'light', 'dark' or none (follow the system setting).
// Loaded as a classic script in <head> as well, so the page does not flash in the wrong theme.
(function () {
    const KEY = 'sv-theme';
    const query = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;

    function stored() {
        try { const v = localStorage.getItem(KEY); return v === 'light' || v === 'dark' ? v : 'system'; } catch { return 'system'; }
    }
    function effective(choice = stored()) {
        return choice === 'system' ? (query && query.matches ? 'dark' : 'light') : choice;
    }
    function apply() {
        const theme = effective();
        document.documentElement.dataset.theme = theme;
        const onStage = document.documentElement.classList.contains('on-stage');
        const meta = document.querySelector('meta[name="theme-color"]');
        if (meta) meta.content = onStage || theme === 'dark' ? '#000000' : '#ffffff';
    }
    function set(choice) {
        try { if (choice === 'system') localStorage.removeItem(KEY); else localStorage.setItem(KEY, choice); } catch { /* private mode */ }
        apply();
    }
    if (window.svTheme) return;
    window.svTheme = { stored, effective, apply, set };
    apply();
    if (query) query.addEventListener('change', apply);
})();
