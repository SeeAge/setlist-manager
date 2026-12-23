/** Small DOM helper: h('div', {class: 'x', onclick: fn}, 'text', child). Text is never parsed as HTML. */
export function h(tag, attrs = {}, ...children) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
        if (v == null || v === false) continue;
        if (k.startsWith('on')) el.addEventListener(k.substring(2), v);
        else if (k === 'style' && typeof v === 'object') {
            for (const [prop, val] of Object.entries(v)) {
                if (val == null) continue;
                if (prop.startsWith('--')) el.style.setProperty(prop, val); else el.style[prop] = val;
            }
        }
        else if (k === 'value' || k === 'checked') el[k] = v;
        else el.setAttribute(k, v === true ? '' : v);
    }
    for (const c of children.flat()) {
        if (c == null || c === false) continue;
        el.append(c instanceof Node ? c : document.createTextNode(String(c)));
    }
    return el;
}

/**
 * Input for a length as "02:00" or "04:25". A time field is quickest to fill in, but browsers with a 12-hour clock
 * would show "02:00 AM", so they get a text field.
 */
export function durationInput(attrs) {
    const { hour12 } = new Intl.DateTimeFormat(navigator.language, { hour: 'numeric' }).resolvedOptions();
    return h('input', hour12 ? { type: 'text', placeholder: '0:00', autocomplete: 'off', ...attrs } : { type: 'time', ...attrs });
}
