const file = vi.hoisted(() => ({ body: "{}" }));

vi.mock("./model_files.js", async() => {
    const rxjs = (await import("../../lib/rx.js")).default;
    return {
        cat: () => rxjs.of(file.body),
        save: () => rxjs.of(null),
        options: () => rxjs.of(["GET"]),
    };
});

const markup = (name) => `<img src="x" alt="${name}" onerror="this.setAttribute('data-ran','yes')">`;

const leaf = (value, extra = {}) => ({
    label: "Field",
    type: "text",
    default: null,
    value,
    ...extra,
});

function eventHandlers($root) {
    return [...$root.querySelectorAll("*")].filter(($el) => (
        [...$el.attributes].some((attr) => attr.name.toLowerCase().startsWith("on"))
    ));
}

describe("form viewer", () => {
    let openForm;

    beforeAll(async() => {
        window.matchMedia = () => ({
            matches: true,
            addEventListener() {},
            removeEventListener() {},
        });
        window.history.pushState({}, "", "/view/invoice.form?share=shared-form");
        openForm = (await import("./application_form.js")).default;
    });

    beforeEach(() => {
        document.body.innerHTML = `<div role="main"></div>`;
    });

    async function render(formSpec) {
        file.body = JSON.stringify(formSpec);
        const $mount = document.createElement("div");
        document.body.appendChild($mount);
        openForm(($page) => $mount.replaceChildren($page));
        await vi.waitFor(() => {
            expect($mount.querySelector("form [name]")).toBeTruthy();
        });
        return $mount.querySelector("form");
    }

    test("renders field names and descriptions from the file as text", async() => {
        const $form = await render({
            notes: leaf("hello", { description: markup("description") }),
            [markup("field")]: leaf("x", { required: true }),
            [markup("group")]: {
                nested: leaf("y", { description: "plain" }),
                broken: "not an object",
            },
            advanced: {
                label: "Advanced",
                type: "enable",
                default: true,
                value: true,
                target: ["secret"],
            },
            secret: leaf("hidden", { id: "secret", description: markup("toggle") }),
        });

        expect(eventHandlers($form)).toEqual([]);
        expect($form.querySelectorAll("img")).toHaveLength(0);
        expect($form.querySelector("[name=\"notes\"]")).toBeTruthy();
        expect($form.querySelector(".mandatory")).toBeTruthy();
        expect($form.textContent).toContain(markup("description"));
        expect($form.textContent).toContain(markup("toggle"));
        expect($form.textContent).toContain(markup("group"));
        expect($form.textContent).toContain("ERR: node[string]");
    });
});
