import rxjs from "../lib/rx.js";
import ajax from "../lib/ajax.js";
import { Chromecast } from "./chromecast.js";

vi.mock("../lib/ajax.js", () => ({ default: vi.fn() }));

describe("Chromecast.createRequest", () => {
    beforeEach(() => {
        window.BEARER_TOKEN = "placeholder-session-credential";
        window.chrome = {
            cast: {
                media: {
                    LoadRequest: class {
                        constructor(media) { this.media = media; }
                    },
                },
            },
        };
        ajax.mockReset();
        ajax.mockReturnValue(rxjs.of({
            responseJSON: { status: "ok", result: "placeholder-cast-capability" },
        }));
    });

    afterEach(() => {
        delete window.BEARER_TOKEN;
        delete window.chrome;
    });

    test("media url carries a file capability, not the session credential", async() => {
        const req = await Chromecast.createRequest({
            contentId: "https://files.example.test/api/files/cat?path=%2Fphoto.jpg",
        });
        const url = new URL(req.media.contentId);

        expect(ajax).toHaveBeenCalledTimes(1);
        expect(ajax.mock.calls[0][0].url).toBe("api/session/cast?path=%2Fphoto.jpg");
        expect(url.searchParams.get("path")).toBe("/photo.jpg");
        expect(url.searchParams.get("cast")).toBe("placeholder-cast-capability");
        expect(url.searchParams.has("authorization")).toBe(false);
        expect(decodeURIComponent(req.media.contentId)).not.toContain(window.BEARER_TOKEN);
    });

    test("forwards the shared link so the server can refuse it", async() => {
        await Chromecast.createRequest({
            contentId: "https://files.example.test/api/files/cat?path=%2Fphoto.jpg&share=abc",
        });
        expect(ajax.mock.calls[0][0].url).toBe("api/session/cast?path=%2Fphoto.jpg&share=abc");
    });

    test("fails when no capability can be issued", async() => {
        ajax.mockReturnValue(rxjs.throwError(() => new Error("Not Allowed")));
        await expect(Chromecast.createRequest({
            contentId: "https://files.example.test/api/files/cat?path=%2Fphoto.jpg",
        })).rejects.toThrow("Not Allowed");
    });
});
