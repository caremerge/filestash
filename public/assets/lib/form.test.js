import { createForm } from "./form.js";
import { formTmpl } from "../components/form.js";

const markup = `<img src="x" onerror="alert(1)">`;

describe("createForm", () => {
    test("renders node and leaf labels from the default template as text", async() => {
        const $form = await createForm({
            [markup]: {
                [markup]: { label: "x", type: "text", default: null, value: "y" },
            },
        }, formTmpl());

        expect($form.querySelector("img")).toBeNull();
        expect($form.querySelector("legend").textContent).toBe(markup);
        expect($form.querySelector("label").textContent).toBe(markup);
        expect($form.querySelector("input").getAttribute("name")).toBe(`${markup}.${markup}`);
    });

    test("renders invalid entries as text", async() => {
        const $form = await createForm({
            [markup]: { field: "not an object" },
        }, formTmpl());

        expect($form.querySelector("img")).toBeNull();
        expect($form.textContent).toContain(`ERR: node[string] path[${markup}] level[1]`);
    });
});
