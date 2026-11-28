import { addItem } from "./cart";
test("adds", () => { expect(addItem([], "a")).toEqual(["a"]); });
