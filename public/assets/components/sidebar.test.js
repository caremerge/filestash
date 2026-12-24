import rxjs from "../lib/rx.js";
import cache, { init as initCache } from "../pages/filespage/cache.js";
import ctrlSidebar from "./sidebar.js";

vi.mock("../model/session.js", () => ({
    getSession: () => rxjs.of({ backendID: "test" }),
}));

const PARENT = "/docs/";
const MARKUP_NAMES = [
    "<img src=x onerror=globalThis.__sidebarScript=1>",
    "\"><img src=x onerror=globalThis.__sidebarScript=1>",
    "'><svg onload=globalThis.__sidebarScript=1>",
    "</div></a></li><img src=x onerror=globalThis.__sidebarScript=1>",
];

async function renderSidebar(files) {
    vi.spyOn(document.body, "clientWidth", "get").mockReturnValue(1400);
    window.history.pushState({}, "", `/files${PARENT}`);
    if (files) {
        await initCache();
        await cache().store(PARENT, { files, permissions: {} });
    }

    const $host = document.createElement("div");
    document.body.replaceChildren($host);
    await ctrlSidebar(($view) => {
        $host.replaceChildren($view);
        return $host;
    });
    return $host;
}

function findRow($root, name) {
    return [...$root.querySelectorAll("li")]
        .find(($li) => $li.querySelector("a > div")?.textContent === name) || null;
}

function expectRenderedAsText($root, name) {
    expect(globalThis.__sidebarScript).toBe(0);
    const handlers = [...$root.querySelectorAll("*")]
        .flatMap(($el) => [...$el.attributes].filter((attr) => attr.name.startsWith("on")));
    expect(handlers).toEqual([]);
    expect($root.querySelectorAll("img:not([alt='directory']):not([alt='close']), svg")).toHaveLength(0);

    const $row = findRow($root, name);
    expect($row).not.toBeNull();
    expect($row.getAttribute("data-path")).toBe(`${PARENT}${name}/`);
    expect($row.getAttribute("title")).toBe(`${PARENT}${name}/`);
}

describe("sidebar directory listing", () => {
    beforeEach(() => {
        globalThis.__sidebarScript = 0;
        localStorage.clear();
    });
    afterEach(() => {
        vi.restoreAllMocks();
    });

    it("renders a directory row for each folder", async() => {
        const $root = await renderSidebar([
            { name: "reports", type: "directory", size: 0, time: 1 },
            { name: "notes.txt", type: "file", size: 4, time: 2 },
            { name: ".hidden", type: "directory", size: 0, time: 3 },
        ]);
        expectRenderedAsText($root, "reports");
        expect($root.querySelectorAll(`[data-path="${PARENT}"] li`)).toHaveLength(1);
    });

    it.each(MARKUP_NAMES)("renders the folder name %s as text", async(name) => {
        const $root = await renderSidebar([
            { name: "reports", type: "directory", size: 0, time: 1 },
            { name, type: "directory", size: 0, time: 2 },
        ]);
        await nextTick();
        expect(findRow($root, "reports")).not.toBeNull();
        expectRenderedAsText($root, name);
    });

    it("renders a cached folder name as text when the sidebar is opened again", async() => {
        const name = MARKUP_NAMES[0];
        await renderSidebar([{ name, type: "directory", size: 0, time: 1 }]);
        const $root = await renderSidebar();
        await nextTick();
        expectRenderedAsText($root, name);
    });
});
