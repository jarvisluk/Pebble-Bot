package ai.pebble.android

import ai.pebble.android.data.DesktopMachine
import ai.pebble.android.data.DesktopMachineVirtualScreen
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.DesktopTargetHelpers
import ai.pebble.android.ui.nav.resolveQuickDesktopDestination
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DesktopTargetSwitcherTest {
    @Test
    fun filterPhysicalTargetsStripsFlatVirtualEntries() {
        val raw = listOf(
            DesktopTarget(id = "host:predator-a0c1", name = "predator", local = true),
            DesktopTarget(id = "virtual:beacon", name = "Virtual Screen · beacon", local = true, virtual = true),
            DesktopTarget(id = "host:mac-mini", name = "Junrongs-Mac-mini", local = false),
            DesktopTarget(id = "host:predator-a0c1:virtual:beacon", name = "predator · Virtual Screen beacon", virtual = true),
            DesktopTarget(id = "linux-node", name = "Linux Node", local = false),
            DesktopTarget(id = "linux-node:virtual:worker", name = "Linux Node · Virtual Screen worker"),
        )
        val physical = DesktopTargetHelpers.filterPhysicalTargets(raw)
        assertEquals(listOf("host:predator-a0c1", "host:mac-mini", "linux-node"), physical.map { it.id })
        assertTrue(DesktopTargetHelpers.isVirtualTarget("host:predator-a0c1:virtual:beacon"))
        assertTrue(DesktopTargetHelpers.isVirtualTarget("virtual:beacon"))
        assertFalse(DesktopTargetHelpers.isVirtualTarget("host:predator-a0c1"))
    }

    @Test
    fun filterActiveVirtualScreensKeepsOnlyRunningAndFrozen() {
        val slots = listOf(
            DesktopMachineVirtualScreen(id = "host:predator-a0c1:virtual:beacon", slot = "beacon", powerState = "running"),
            DesktopMachineVirtualScreen(id = "host:predator-a0c1:virtual:atlas", slot = "atlas", powerState = "frozen"),
            DesktopMachineVirtualScreen(id = "host:predator-a0c1:virtual:released", slot = "released", powerState = "stopped"),
            DesktopMachineVirtualScreen(id = "host:predator-a0c1:virtual:unstarted", slot = "unstarted", powerState = null),
            DesktopMachineVirtualScreen(id = "host:predator-a0c1:virtual:beacon", slot = "beacon", powerState = "running"),
        )
        val active = DesktopTargetHelpers.filterActiveVirtualScreens(slots)
        assertEquals(listOf("beacon:running", "atlas:frozen"), active.map { "${it.slot}:${it.powerState}" })
    }

    @Test
    fun resolveBasePhysicalTargetAndMachineLookupMapVirtualBackToHost() {
        val targets = listOf(
            DesktopTarget(id = "host:predator-a0c1", canonicalId = "host:predator-a0c1", local = true),
            DesktopTarget(id = "host:mac-mini", canonicalId = "host:mac-mini", local = false),
            DesktopTarget(id = "linux-node", canonicalId = "node:linux-node", local = false),
        )
        assertEquals("beacon", DesktopTargetHelpers.extractVirtualSlot("host:predator-a0c1:virtual:beacon"))
        assertEquals("host:predator-a0c1", DesktopTargetHelpers.resolveBasePhysicalTarget("virtual:beacon", targets, "predator-a0c1"))
        assertEquals("host:predator-a0c1", DesktopTargetHelpers.resolveBasePhysicalTarget("host:predator-a0c1:virtual:beacon", targets, "mac-mini"))
        assertEquals("linux-node", DesktopTargetHelpers.resolveBasePhysicalTarget("node:linux-node:virtual:worker", targets, "mac-mini"))

        val machines = listOf(
            DesktopMachine(machineId = "host:predator-a0c1", hostId = "predator-a0c1", primaryTargetId = "host:predator-a0c1", canonicalId = "host:predator-a0c1"),
            DesktopMachine(machineId = "node:linux-node", nodeId = "linux-node", primaryTargetId = "linux-node", canonicalId = "node:linux-node"),
        )
        assertEquals(
            "host:predator-a0c1",
            DesktopTargetHelpers.findMachineForTarget("host:predator-a0c1:virtual:beacon", machines, "mac-mini")?.machineId,
        )
        assertEquals(
            "node:linux-node",
            DesktopTargetHelpers.findMachineForTarget("linux-node:virtual:worker", machines, "mac-mini")?.machineId,
        )
    }

    @Test
    fun resolveQuickDesktopDestinationIgnoresVirtualEntriesWhenChoosingSinglePhysicalMachine() {
        val targets = listOf(
            DesktopTarget(id = "host:predator-a0c1", name = "predator", local = true),
            DesktopTarget(id = "host:predator-a0c1:virtual:beacon", name = "predator · Virtual Screen beacon", virtual = true),
        )
        val dest = resolveQuickDesktopDestination(
            takeovers = emptyList(),
            targets = targets,
            activeDesktopTarget = "host:predator-a0c1",
        )
        assertFalse(dest.gridMode)
        assertEquals("host:predator-a0c1", dest.target)
    }
}
