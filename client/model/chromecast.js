import { currentShare, http_get, objectGet } from "../helpers/";

class ChromecastManager {
    init() {
        return new Promise((done) => {
            const script = document.createElement("script");
            script.src = "https://www.gstatic.com/cv/js/sender/v1/cast_sender.js?loadCastFramework=1";
            script.onerror = () => done()
            window["__onGCastApiAvailable"] = function(isAvailable) {
                if (isAvailable) cast.framework.CastContext.getInstance().setOptions({
                    receiverApplicationId: chrome.cast.media.DEFAULT_MEDIA_RECEIVER_APP_ID,
                    autoJoinPolicy: chrome.cast.AutoJoinPolicy.ORIGIN_SCOPED,
                });
                done();
            };
            document.head.appendChild(script)
        });
    }

    origin() {
        return location.origin;
    };

    createLink(apiPath) {
        const shareID = currentShare();
        if (shareID) {
            const target = new URL(this.origin() + apiPath);
            target.searchParams.append("share", shareID);
            return target.toString();
        }
        const target = new URL(this.origin() + apiPath)
        return target.toString();
    }

    createRequest(mediaInfo) {
        // The default receiver cannot send headers, so the media url has to carry its own
        // credential. It is a capability scoped to that one file, never the user session.
        const target = new URL(mediaInfo.contentId);
        const params = new URLSearchParams({ path: target.searchParams.get("path") || "" });
        const share = target.searchParams.get("share");
        if (share) params.set("share", share);
        return http_get("/api/session/cast?" + params.toString()).then((data) => {
            target.searchParams.set("cast", data.result);
            mediaInfo.contentId = target.toString();
            return new chrome.cast.media.LoadRequest(mediaInfo);
        });
    }

    context() {
        if (!objectGet(window.chrome, ["cast", "isAvailable"])) {
            return;
        }
        return cast.framework.CastContext.getInstance();
    }
    session() {
        const context = this.context();
        if (!context) return;
        return context.getCurrentSession();
    }
    media() {
        const session = this.session();
        if (!session) return;
        return session.getMediaSession();
    }
}

export const Chromecast = new ChromecastManager();
