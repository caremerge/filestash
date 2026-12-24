import { htmlPopup, textPopup, textLabels } from "./application_map.js";

const HANDLER = `<img src="x" onerror="window.__ran=true">`;

describe("map viewer popups", () => {
    test("text popups render markup as plain text", () => {
        const $popup = textPopup(HANDLER);
        expect($popup.children.length).toBe(0);
        expect($popup.textContent).toBe(HANDLER);
        expect(textPopup(42).textContent).toBe("42");
        expect(textPopup(undefined).textContent).toBe("");
    });

    test("html popups keep basic formatting", () => {
        const $popup = htmlPopup(`<p>Paris <b>centre</b><br><i>48.85</i></p><ul><li>one</li></ul>`);
        expect($popup.innerHTML).toBe(`<p>Paris <b>centre</b><br><i>48.85</i></p><ul><li>one</li></ul>`);
    });

    test.each([
        ["event handler on an allowed tag", `<b onclick="x()" style="color:red">bold</b>`, "<b>bold</b>"],
        ["image with an error handler", `before${HANDLER}after`, "beforeafter"],
        ["svg with an onload handler", `<svg onload="x()"><text>t</text></svg>`, "t"],
        ["iframe srcdoc", `<iframe srcdoc="<script>x()</script>"></iframe>`, ""],
        ["javascript link", `<a href="javascript:x()">link</a>`, "link"],
        ["details toggle handler", `<details open ontoggle="x()">d</details>`, "d"],
        ["script tag", `<script>x()</script>ok`, "ok"],
        ["template", `<template>${HANDLER}</template>ok`, "ok"],
        ["escaped markup", `&lt;img src=x onerror=x()&gt;`, "&lt;img src=x onerror=x()&gt;"],
    ])("html popups strip %s", (_, input, expected) => {
        expect(htmlPopup(input).innerHTML).toBe(expected);
    });

    test.each([
        `<math><mtext><table><mglyph><style>${HANDLER}`,
        `<noscript><p title="</noscript>${HANDLER}"></p></noscript>`,
        `<svg><foreignObject><div onmouseover="x()">${HANDLER}</div></foreignObject></svg>`,
        `<form><button formaction="javascript:x()">go</button></form>`,
    ])("html popups never keep attributes or active elements: %s", (input) => {
        htmlPopup(input).querySelectorAll("*").forEach(($el) => {
            expect($el.attributes.length).toBe(0);
            expect($el.namespaceURI).toBe("http://www.w3.org/1999/xhtml");
            expect(["IMG", "SVG", "MATH", "STYLE", "SCRIPT", "A", "FORM", "BUTTON", "IFRAME"]).not.toContain($el.tagName);
        });
    });

    test("layer control labels are escaped", () => {
        const layer = {};
        const labels = textLabels({ [HANDLER]: layer, roads: layer });
        expect(Object.keys(labels)).toEqual([
            `&lt;img src=&quot;x&quot; onerror=&quot;window.__ran=true&quot;&gt;`,
            "roads",
        ]);
        expect(labels.roads).toBe(layer);
    });
});
