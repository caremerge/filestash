import { createElement } from "../../lib/skeleton/index.js";
import rxjs from "../../lib/rx.js";
import { qs } from "../../lib/dom.js";
import { extname } from "../../lib/path.js";
import { loadCSS, loadJS } from "../../helpers/loader.js";
import { getFilename, getDownloadUrl } from "./common.js";

import { renderMenubar, buttonDownload } from "./component_menubar.js";
import { cat } from "./model_files.js";

const DEFAULT_TILE_SERVER = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"; // "https://cartodb-basemaps-a.global.ssl.fastly.net/light_all/{z}/{x}/{y}.png",

const PLUGINS = [
    "plugin_grayscale",
    // ... add more plugins via frontend override
];

export default async function(render) {
    const $page = createElement(`
        <div class="component_map">
            <component-menubar></component-menubar>
            <div id="map"></div>
        </div>
    `);
    render($page);
    renderMenubar(
        qs($page, "component-menubar"),
        buttonDownload(getFilename(), getDownloadUrl()),
    );

    const map = window.L.map("map");

    const fileview = [getFilename()];
    for (let i=0; i<fileview.length; i++) {
        await cat(fileview[i]).pipe(rxjs.mergeMap(async(content) => {
            switch (extname(fileview[i])) {
            case "geojson":
                return loadGeoJSON(map, content);
            case "wms":
                return loadWMS(map, content);
            default:
                throw new Error("Not Supported");
            }
        })).toPromise();
    }

    for (let i=0; i<PLUGINS.length; i++) {
        await import(`./application_map/${PLUGINS[i]}.js`)
            .then(async(module) => await module.default({ map, $page }));
    }
}

export async function init() {
    await Promise.all([
        loadJS(import.meta.url, "../../lib/vendor/leaflet/leaflet.js"),
        loadCSS(import.meta.url, "../../lib/vendor/leaflet/leaflet.css"),
        loadCSS(import.meta.url, "./application_map.css"),
    ]);
}

function loadGeoJSON(map, content) {
    window.L.tileLayer(DEFAULT_TILE_SERVER, { maxZoom: 21 }).addTo(map);

    const overlay = { global: window.L.layerGroup([]) };
    let n = 0;
    const geojson = window.L.geoJSON(JSON.parse(content), {
        onEachFeature: (feature, shape) => {
            n += 1;
            if (n > 10000) return;
            const { group = "global", ...props } = feature.properties || {};
            const featureObject = (function() {
                if (props["name"]) shape = shape.bindPopup(textPopup(props["name"]));
                switch (props["popup::type"]) {
                case "text":
                    shape = shape.bindPopup(textPopup(props["popup::content"]));
                    break;
                case "html":
                    shape = shape.bindPopup(htmlPopup(props["popup::content"]), {
                        className: "leaflet-measure-resultpopup",
                        autoPanPadding: [10, 10],
                    });
                    break;
                }
                return shape;
            })(feature.geometry || {});
            if (!featureObject) return;
            if (!overlay[group]) overlay[group] = window.L.layerGroup([]);
            overlay[group].addLayer(featureObject);
        }
    });

    // center map around bounds
    const center = geojson.getBounds().getCenter();
    const zoom = (function(p1, p2) {
        const distance = Math.log10(1 + Math.abs(p1.lat - p2.lat) + Math.abs(p1.lng - p2.lng));
        const [a, b] = distance > 0.5 ? [-4, 11] : [-15, 15];
        return Math.floor(a * distance + b);
    })(geojson.getBounds().getNorthEast(), geojson.getBounds().getSouthWest());
    map.setView([center.lat, center.lng], zoom);

    // display everything
    Object.keys(overlay).forEach((key) => overlay[key].addTo(map));
    delete overlay["global"];
    if (Object.keys(overlay).length > 0) window.L.control.layers({}, textLabels(overlay)).addTo(map);
}

// Leaflet renders string popup content and layer control labels with innerHTML,
// so anything coming from the file is handed over as DOM nodes or escaped text.
export function textPopup(value) {
    const $label = document.createElement("div");
    $label.textContent = String(value ?? "");
    return $label;
}

const HTML_POPUP_TAGS = new Set([
    "B", "I", "U", "S", "EM", "STRONG", "SMALL", "MARK", "SUB", "SUP", "BR", "HR",
    "P", "DIV", "SPAN", "PRE", "CODE", "BLOCKQUOTE", "H1", "H2", "H3", "H4", "H5", "H6",
    "UL", "OL", "LI", "DL", "DT", "DD", "TABLE", "CAPTION", "THEAD", "TBODY", "TFOOT", "TR", "TH", "TD",
]);
const HTML_POPUP_DROPPED_TAGS = new Set(["SCRIPT", "STYLE", "TEMPLATE", "TEXTAREA", "TITLE"]);

export function htmlPopup(html) {
    const $label = document.createElement("div");
    const doc = new DOMParser().parseFromString(String(html ?? ""), "text/html");
    const copy = ($from, $to) => $from.childNodes.forEach(($node) => {
        if ($node.nodeType === Node.TEXT_NODE) {
            $to.appendChild(document.createTextNode($node.nodeValue));
        } else if ($node.nodeType !== Node.ELEMENT_NODE || HTML_POPUP_DROPPED_TAGS.has($node.tagName)) {
            // comments, scripts, styles and the like are left out entirely
        } else if (HTML_POPUP_TAGS.has($node.tagName) && $node.namespaceURI === "http://www.w3.org/1999/xhtml") {
            // attributes are never copied: no event handlers, urls or styles survive
            copy($node, $to.appendChild(document.createElement($node.tagName)));
        } else {
            copy($node, $to);
        }
    });
    copy(doc.body, $label);
    return $label;
}

function escapeHTML(str) {
    return String(str)
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;")
        .replace(/'/g, "&#39;");
}

export function textLabels(layers) {
    return Object.keys(layers).reduce((acc, name) => {
        acc[escapeHTML(name)] = layers[name];
        return acc;
    }, {});
}

function loadWMS(map, content) {
    const parser = new DOMParser();
    const xmlDoc = parser.parseFromString(content, "application/xml");
    const svcURL = (function() {
        const svc = xmlDoc.querySelector("Capability OnlineResource");
        if (!svc) return "";
        return svc.getAttribute("xlink:href");
    }());
    let _layer = "";
    const baseLayers = {};
    xmlDoc.querySelectorAll("Layer").forEach((layer) => {
        _layer = layer.querySelector("Name").textContent;
        baseLayers[layer.querySelector("Title").textContent] = window.L.tileLayer.wms(svcURL, {
            layers: _layer,
        });
    });
    map.setView([0, 0], 1);
    window.L.tileLayer.wms(svcURL, { layers: _layer }).addTo(map);
    window.L.control.layers(textLabels(baseLayers), {}).addTo(map);
}
