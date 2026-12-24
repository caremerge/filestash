import { getFilename, getDownloadUrl } from "./common.js";
import ComponentMenubar, { buttonDownload } from "./component_menubar.js";

const FILENAME = "report\"><img src=\"x\" onerror=\"alert(1)\">.bin";

function inlineHandlers($root) {
    return [...$root.querySelectorAll("*")].flatMap(($el) => (
        [...$el.attributes].map(({ name }) => name).filter((name) => /^on/i.test(name))
    ));
}

describe("viewer menubar", () => {
    afterEach(() => {
        document.body.innerHTML = "";
        window.history.pushState({}, "", "/");
    });

    it("renders the filename from the path as text", () => {
        window.history.pushState({}, "", "/view/docs/" + encodeURIComponent(FILENAME));
        const $menubar = new ComponentMenubar();
        document.body.appendChild($menubar);

        expect($menubar.querySelector("img")).toBeNull();
        expect(inlineHandlers($menubar)).toEqual([]);
        expect($menubar.querySelector(".titlebar").textContent).toBe(FILENAME);
    });

    it("renders the filename from the hash as text", () => {
        window.history.pushState({}, "", "/view/docs/notes.bin#/" + encodeURIComponent(FILENAME));
        const $menubar = new ComponentMenubar();
        document.body.appendChild($menubar);

        expect($menubar.querySelector("img")).toBeNull();
        expect(inlineHandlers($menubar)).toEqual([]);
        expect($menubar.querySelector(".titlebar").textContent).toBe(FILENAME);
    });

    it("sets the download button filename as an attribute value", () => {
        window.history.pushState({}, "", "/view/docs/" + encodeURIComponent(FILENAME));
        const $button = buttonDownload(getFilename(), getDownloadUrl());

        expect($button.querySelectorAll("img").length).toBe(1);
        expect(inlineHandlers($button)).toEqual([]);
        const $link = $button.querySelector("a");
        expect($link.getAttribute("download")).toBe(FILENAME);
        expect($link.getAttribute("href")).toBe(getDownloadUrl());
    });
});
