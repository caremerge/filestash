import { existsSync } from "node:fs";
import { createServer } from "node:http";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const FLAG = "pdfFontMatrixEvaluated";

// Type 1 font programs are eexec encrypted; the first cipher bytes must not look like hex.
function eexecEncrypt(plain) {
    const isHex = (b) => /[0-9a-fA-F]/.test(String.fromCharCode(b));
    for (let n = 0; n < 32; n++) {
        const body = Buffer.concat([Buffer.from([0x80 + (n % 20), 0x01, 0xff, n]), plain]);
        const out = Buffer.alloc(body.length);
        let r = 55665;
        for (let i = 0; i < body.length; i++) {
            out[i] = body[i] ^ (r >> 8);
            r = ((out[i] + r) * 52845 + 22719) & 0xffff;
        }
        if (!out.subarray(0, 4).every(isHex)) return out;
    }
    throw new Error("unable to encrypt font program");
}

function makePDF(fontMatrix) {
    const glyph = Buffer.from([139, 139, 13, 139, 139, 21, 239, 239, 5, 14]).toString("latin1");
    const header = Buffer.from(
        "%!PS-AdobeFont-1.0: Test 001.001\n11 dict begin\n/FontName /Test def\n/PaintType 0 def\n" +
        "/FontType 1 def\n/FontBBox {0 0 1000 1000} readonly def\n/Encoding StandardEncoding def\n" +
        "currentdict end\ncurrentfile eexec\n",
        "latin1",
    );
    const eexec = eexecEncrypt(Buffer.from(
        "dup /Private 16 dict dup begin\n/lenIV -1 def\n/CharStrings 2 dict dup begin\n" +
        `/.notdef ${glyph.length} RD ${glyph} ND\n/A ${glyph.length} RD ${glyph} ND\n` +
        "end\nend\nreadonly put\nnoaccess put\n",
        "latin1",
    ));
    const font = Buffer.concat([header, eexec]).toString("latin1");
    const content = "BT /F1 24 Tf 100 100 Td (A) Tj ET";
    const objects = [
        "<< /Type /Catalog /Pages 2 0 R >>",
        "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
        "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Contents 4 0 R /Resources << /Font << /F1 7 0 R >> >> >>",
        `<< /Length ${content.length} >>\nstream\n${content}\nendstream`,
        `<< /Length ${font.length} /Length1 ${header.length} /Length2 ${eexec.length} /Length3 0 >>\nstream\n${font}\nendstream`,
        "<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontBBox [0 0 1000 1000] /Ascent 800 /Descent -200 /CapHeight 700 /ItalicAngle 0 /FontFile 5 0 R >>",
        `<< /Type /Font /Subtype /Type1 /BaseFont /Test /FirstChar 65 /LastChar 65 /Widths [600] /FontMatrix [${fontMatrix.join(" ")}] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding >>`,
    ];
    let pdf = "%PDF-1.4\n";
    const offsets = objects.map((obj, i) => {
        const offset = pdf.length;
        pdf += `${i + 1} 0 obj\n${obj}\nendobj\n`;
        return offset;
    });
    const xref = pdf.length;
    pdf += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
    pdf += offsets.map((offset) => `${String(offset).padStart(10, "0")} 00000 n \n`).join("");
    pdf += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
    return Buffer.from(pdf, "latin1");
}

function mockCanvas() {
    window.Path2D = class Path2D {};
    window.HTMLCanvasElement.prototype.getContext = function() {
        const noop = () => {};
        const state = { canvas: this };
        return this.ctx ||= new Proxy(state, {
            get(obj, prop) {
                if (prop in obj) return obj[prop];
                if (prop === "measureText") return () => ({ width: 10 });
                if (prop === "getImageData") return () => ({ data: new Uint8ClampedArray(4) });
                if (prop === "getTransform") return () => ({ a: 1, b: 0, c: 0, d: 1, e: 0, f: 0 });
                return noop;
            },
        });
    };
}

describe("viewerpage::pdf", () => {
    let server;
    let file = Buffer.alloc(0);
    let viewer;

    beforeAll(async() => {
        mockCanvas();
        server = createServer((req, res) => {
            res.setHeader("Content-Type", "application/pdf");
            res.end(file);
        });
        await new Promise((done) => server.listen(0, "127.0.0.1", done));
        window.history.pushState({}, "", "/view/report.pdf");
        document.head.insertAdjacentHTML("beforeend", `<base href="http://127.0.0.1:${server.address().port}/">`);

        const vendor = ["assets/lib/vendor/pdfjs", "public/assets/lib/vendor/pdfjs"]
            .map((dir) => join(process.cwd(), dir))
            .find((dir) => existsSync(join(dir, "pdf.js")));
        window.pdfjsLib = await import(pathToFileURL(join(vendor, "pdf.js")).href);
        window.pdfjsLib.GlobalWorkerOptions.workerSrc = pathToFileURL(join(vendor, "pdf.worker.js")).href;
        viewer = (await import("./application_pdf.js")).default;
    });

    afterAll(() => new Promise((done) => server.close(done)));

    beforeEach(() => {
        delete globalThis[FLAG];
    });

    const open = async(pdf) => {
        file = pdf;
        const $root = document.createElement("div");
        $root.setAttribute("role", "main");
        document.body.replaceChildren($root);
        await viewer(($node) => $root.replaceChildren($node));
        for (let i = 0; i < 200; i++) {
            if ($root.querySelector(".error-page") || $root.querySelectorAll("br").length === 2) return $root;
            await new Promise((done) => setTimeout(done, 20));
        }
        throw new Error("timeout while rendering the pdf");
    };

    it("renders a pdf", async() => {
        const $root = await open(makePDF([0.001, 0, 0, 0.001, 0, 0]));
        expect($root.querySelector(".error-page")).toBeNull();
        expect($root.querySelector("canvas")).not.toBeNull();
    });

    it.each([0, 4, 5])("ignores code in the font matrix at index %i", async(index) => {
        const matrix = [0.001, 0, 0, 0.001, 0, 0];
        matrix[index] = `(0\\);globalThis.${FLAG}=true;//)`;
        await open(makePDF(matrix));
        expect(globalThis[FLAG]).toBeUndefined();
    });
});
