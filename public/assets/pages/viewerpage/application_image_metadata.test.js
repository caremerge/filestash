import { vi } from "vitest";
import componentMetadata from "./application_image_metadata.js";
import rxjs from "../../lib/rx.js";

const MARKUP = "<img src=\"x\" onerror=\"window.__exifHandlerRan=true\">";

async function renderPanel(tags) {
    window.EXIF = {
        getData: (img, callback) => callback.call(img),
        getAllTags: () => tags,
    };
    const $host = document.createElement("div");
    document.body.appendChild($host);
    const load$ = new rxjs.BehaviorSubject(null);
    await componentMetadata(($view) => $host.replaceChildren($view), { toggle: () => {}, load$ });
    load$.next(document.createElement("img"));
    await vi.waitFor(() => {
        if (!$host.querySelector(".more_container .meta_key")) throw new Error("metadata not rendered");
    }, { timeout: 2000 });
    return $host;
}

describe("image information panel", () => {
    afterEach(() => {
        document.body.replaceChildren();
        delete window.EXIF;
    });

    it("renders EXIF text values as text", async() => {
        const $host = await renderPanel({ ImageDescription: "holiday " + MARKUP });
        const $meta = $host.querySelector(".more_container .meta_key");
        expect($meta.querySelector(".title").textContent).toBe(" Image Description: ");
        expect($meta.querySelector(".value").textContent).toBe("holiday " + MARKUP);
        expect($host.querySelector("[onerror]")).toBeNull();
    });

    it("renders EXIF tag names as text", async() => {
        const key = "<img src=x onerror=alert(1)>";
        const $host = await renderPanel({ [key]: "value" });
        expect($host.querySelector(".more_container .title").textContent).toBe(key + ": ");
        expect($host.querySelector("[onerror]")).toBeNull();
    });

    it("does not inject text GPS coordinates into the map link", async() => {
        const $host = await renderPanel({
            GPSLatitude: "\"><img src=x onerror=alert(1)>",
            GPSLatitudeRef: "N",
            GPSLongitude: [2, 21, 0],
            GPSLongitudeRef: "E",
        });
        const $link = $host.querySelector(".component_mapshot a");
        expect($link.getAttributeNames()).toEqual(["href"]);
        expect($link.getAttribute("href")).toBe("https://www.google.com/maps/search/?api=1&query=null,2.35");
        expect($host.querySelector("[onerror]")).toBeNull();
    });
});
