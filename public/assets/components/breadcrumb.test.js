import shell from "./decorator_shell_filemanager.js";

// shorter than the breadcrumb truncation limit so the label is rendered whole
const MARKUP_SEGMENT = "<img src=x onerror=xss()>";
const ATTRIBUTE_SEGMENT = "\"><img src=x onerror=xss()>";
const ELEMENT_SEGMENT = "\"></component-breadcrumb><img src=x onerror=xss()><i x=\"";

function filesPath(segments) {
    return "/files/" + segments.map((segment) => encodeURIComponent(segment)).join("/") + "/";
}

function eventHandlers(root) {
    const found = [];
    for (const el of root.querySelectorAll("*")) {
        for (const name of el.getAttributeNames()) {
            if (!name.toLowerCase().startsWith("on")) continue;
            found.push(name + "=" + el.getAttribute(name));
        }
    }
    return found;
}

async function mountFileManager(pathname, previous) {
    window.CONFIG = { name: "Filestash" };
    window.history.replaceState({ previous }, "", pathname);
    document.body.innerHTML = "";
    let fileManagerStarted = false;
    const renderShell = shell(() => {
        fileManagerStarted = true;
    });
    const root = document.createElement("div");
    document.body.appendChild(root);
    await renderShell((view) => root.replaceChildren(view));
    return { breadcrumb: root.querySelector("component-breadcrumb"), fileManagerStarted };
}

describe("file manager breadcrumb", () => {
    test("shows ordinary path segments as text", async() => {
        const { breadcrumb, fileManagerStarted } = await mountFileManager(filesPath(["reports", "2024"]));
        expect(fileManagerStarted).toBe(true);
        expect(breadcrumb.textContent).toContain("reports");
        expect(breadcrumb.textContent).toContain("2024");
        expect(eventHandlers(breadcrumb)).toEqual([]);
    });

    test("links each ancestor to its folder", async() => {
        const { breadcrumb } = await mountFileManager(filesPath(["a?b#c", "100%", "notes"]));
        const $links = [...breadcrumb.querySelectorAll("a.label")];
        expect($links.map(($a) => $a.getAttribute("href"))).toEqual([
            "/files/",
            "/files/a%3Fb%23c/",
            "/files/a%3Fb%23c/100%25/",
        ]);
        expect($links.map(($a) => $a.closest("[data-path]").getAttribute("data-path"))).toEqual([
            "/",
            "/a?b#c/",
            "/a?b#c/100%/",
        ]);
    });

    test("renders markup in the current folder name as text", async() => {
        const { breadcrumb, fileManagerStarted } = await mountFileManager(filesPath([MARKUP_SEGMENT]));
        expect(fileManagerStarted).toBe(true);
        expect(eventHandlers(breadcrumb)).toEqual([]);
        expect(breadcrumb.textContent).toContain(MARKUP_SEGMENT);
    });

    test("renders markup in an ancestor folder name as text", async() => {
        const { breadcrumb } = await mountFileManager(filesPath([MARKUP_SEGMENT, "notes"]));
        expect(eventHandlers(breadcrumb)).toEqual([]);
        expect(breadcrumb.textContent).toContain(MARKUP_SEGMENT);
    });

    test("renders markup in a collapsed ancestor folder name as text", async() => {
        const { breadcrumb } = await mountFileManager(filesPath([MARKUP_SEGMENT, "a", "b", "c", "d", "e"]));
        expect(breadcrumb.querySelector(".title")).not.toBeNull();
        expect(eventHandlers(breadcrumb)).toEqual([]);
    });

    test("keeps quotes in a folder name inside the data-path attribute", async() => {
        const { breadcrumb } = await mountFileManager(filesPath([ATTRIBUTE_SEGMENT, "notes"]));
        expect(eventHandlers(breadcrumb)).toEqual([]);
        expect(breadcrumb.querySelector("img[src='x']")).toBeNull();
        expect(breadcrumb.querySelector(".n1").getAttribute("data-path")).toBe("/" + ATTRIBUTE_SEGMENT + "/");
    });

    test("keeps quotes in the previous path inside the path attribute", async() => {
        const { breadcrumb } = await mountFileManager(filesPath(["notes"]), filesPath([ELEMENT_SEGMENT]));
        expect(eventHandlers(breadcrumb.parentElement)).toEqual([]);
        expect(breadcrumb.parentElement.querySelector("img[src='x']")).toBeNull();
    });
});
