import { getDownloadUrl } from "./common.js";
import downloader from "./application_downloader.js";

const FILENAME = "report\"><img src=\"x\" onerror=\"alert(1)\">.bin";

describe("viewer downloader", () => {
    afterEach(() => {
        document.body.innerHTML = "";
        window.history.pushState({}, "", "/");
    });

    it("sets the download link filename as an attribute value", async() => {
        window.history.pushState({}, "", "/view/docs/" + encodeURIComponent(FILENAME));
        const $host = document.createElement("div");
        document.body.appendChild($host);
        await downloader(($view) => $host.replaceChildren($view));

        expect($host.querySelector("img")).toBeNull();
        const $link = $host.querySelector(".download_button a");
        expect([...$link.attributes].map(({ name }) => name).sort()).toEqual(["download", "href"]);
        expect($link.getAttribute("download")).toBe(FILENAME);
        expect($link.getAttribute("href")).toBe(getDownloadUrl());
    });
});
