// Tests for the room choice of Verwarming (#175): one choice per room, its
// value the room's radiator ids, so a room with two radiators counts both,
// each once; each radiator of such a room stays a choice of its own.
import { test } from "node:test";
import assert from "node:assert/strict";
import { roomChoices, roomChoice, roomName, roomKey } from "../static/usageview.js";

const addr = {
  rooms: [
    { id: 11, name: "Woonkamer", rad_nr: 4 },
    { id: 12, name: "Keuken", rad_nr: 3 },
    { id: 13, name: "Woonkamer", rad_nr: 2 },
    { id: 14, name: "", rad_nr: 1 },
  ],
  room_groups: [
    { name: "Woonkamer", ids: [11, 13] },
    { name: "Keuken", ids: [12] },
    { name: "", ids: [14] },
  ],
};

test("one choice per room, then each radiator of a room with more", () => {
  const list = roomChoices(addr);
  assert.deepEqual(list.map((c) => c.value), ["11,13", "11", "13", "12", "14"]);
  assert.deepEqual(list.map((c) => c.label), ["Woonkamer (2 radiatoren)", "Woonkamer · radiator 4", "Woonkamer · radiator 2", "Keuken", "Radiator 1"]);
  // the room counts each of its radiators once
  assert.deepEqual(list[0].ids, [11, 13]);
  // every radiator is still a choice of its own (as before rooms were grouped)
  for (const r of addr.rooms) assert.ok(list.some((c) => c.value === String(r.id)), `radiator ${r.id}`);
  assert.equal(new Set(list.map((c) => c.value)).size, list.length);
});

test("a saved value finds its choice; an unknown one finds none", () => {
  assert.equal(roomChoice(addr, "11,13").name, "Woonkamer");
  assert.equal(roomChoice(addr, "13").name, "Woonkamer · radiator 2"); // one radiator, as saved before rooms were grouped
  assert.deepEqual(roomChoice(addr, "13").ids, [13]);
  assert.equal(roomChoice(addr, "12").value, "12");
  assert.equal(roomChoice(addr, "99"), null);
  assert.equal(roomChoice(addr, "11,99"), null);
  assert.equal(roomChoice(addr, ""), null);
});

test("room names compare as the gateway's roomGroups: case and spaces do not count", () => {
  assert.equal(roomKey("  Slaap   kamer\t"), "slaap kamer");
  assert.equal(roomKey("slaap kamer"), roomKey(" SLAAP  KAMER "));
  assert.notEqual(roomKey("Slaapkamer"), roomKey("Slaap kamer"));
  const a = { rooms: [
    { id: 1, name: "  Slaap   kamer", rad_nr: 1 },
    { id: 2, name: "slaap kamer ", rad_nr: 2 },
    { id: 3, name: "Zolder ", rad_nr: 3 },
    { id: 4, name: "  ", rad_nr: 4 },
  ] };
  assert.equal(roomName(a.rooms[0], a), "Slaap kamer · radiator 1");
  assert.equal(roomName(a.rooms[1], a), "slaap kamer · radiator 2");
  assert.equal(roomName(a.rooms[2], a), "Zolder");
  assert.equal(roomName(a.rooms[3], a), "Radiator 4");
  // the gateway's group name is tidied the same way
  const list = roomChoices({ ...a, room_groups: [{ name: "Slaap kamer", ids: [1, 2] }, { name: "Zolder", ids: [3] }, { name: "", ids: [4] }] });
  assert.deepEqual(list.map((c) => c.label), ["Slaap kamer (2 radiatoren)", "Slaap kamer · radiator 1", "Slaap kamer · radiator 2", "Zolder", "Radiator 4"]);
});

test("without room_groups (an older gateway) every radiator is its own room", () => {
  const list = roomChoices({ rooms: addr.rooms });
  assert.deepEqual(list.map((c) => c.value), ["11", "12", "13", "14"]);
});
