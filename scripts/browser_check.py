"""Use every part of the pages in a real browser, against our own local service."""

import argparse
import asyncio
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import subprocess
import time
import urllib.request

from playwright.async_api import async_playwright, expect

ROOT = Path(__file__).resolve().parents[1]
CHECKS = []


def record(name, **details):
    CHECKS.append({"case": name, "passed": True, **details})
    print("PASS " + name, flush=True)


async def main(args):
    origin = args.url
    output = ROOT / "runtime" / "browser"
    output.mkdir(parents=True, exist_ok=True)
    (output / "browser-checks.json").write_text(
        json.dumps(
            {
                "passed": False,
                "status": "in_progress",
                "started_utc": datetime.now(timezone.utc).isoformat(),
            }
        )
        + "\n",
        encoding="utf-8",
        newline="\n",
    )
    screenshots = output / "screenshots"
    screenshots.mkdir(parents=True, exist_ok=True)
    errors = []
    async with async_playwright() as playwright:
        browser = await playwright.chromium.launch(channel="chromium")
        context = await browser.new_context(
            viewport={"width": 1440, "height": 1050},
            accept_downloads=True,
        )
        page = await context.new_page()
        page.on("pageerror", lambda error: errors.append(str(error)))
        await page.goto(origin)
        await expect(page.locator("#title")).to_have_text("Cut off, then back")
        await expect(page.locator("#verdict")).to_have_text("Did what it should")
        await expect(page.locator("#flight .packet").first).to_be_visible()
        record("recorded_suite_and_actual_packet_chart_loaded")
        await page.screenshot(
            path=str(screenshots / "blackout-recovery.png"), full_page=True
        )

        state = await (await context.request.get(origin + "/api/state")).json()
        for profile in ["reorder", "blackhole", "cancel", "delay"]:
            run = next(
                item for item in state["runs"] if item["profile"]["id"] == profile
            )
            await page.locator(f'[data-run-id="{run["id"]}"]').click()
            await expect(page.locator("#run-id")).to_have_text(run["id"])
            await expect(page.locator("#verdict")).to_have_text("Did what it should")
            if profile == "blackhole":
                await expect(page.locator(".stream-status.error")).to_have_count(3)
            if profile == "cancel":
                await expect(page.locator(".stream-status.error")).to_have_count(1)
            record("recorded_" + profile + "_outcome_visible", run_id=run["id"])
            await page.screenshot(
                path=str(screenshots / f"{profile}.png"), full_page=True
            )

        await page.locator("#event-filter").select_option("forwarded")
        await page.locator("#events tr").first.press("Enter")
        await expect(page.locator("#detail")).to_contain_text("its whole story")
        record("keyboard_event_selection_reveals_exact_packet_links")
        previous = await page.locator("#events tr").count()
        await page.locator("#more-events").click()
        assert await page.locator("#events tr").count() > previous
        record("bounded_event_table_expands")
        await page.locator("#event-filter").select_option("fault")

        run_id = await page.locator("#run-id").inner_text()
        expected_bytes = (
            ROOT / "evidence" / "runs" / run_id / "result.json"
        ).read_bytes()
        async with page.expect_download() as download_info:
            await page.locator("#export").click()
        download = await download_info.value
        destination = ROOT / "runtime" / "downloads" / download.suggested_filename
        destination.parent.mkdir(parents=True, exist_ok=True)
        await download.save_as(str(destination))
        assert destination.read_bytes() == expected_bytes
        record(
            "native_browser_download_bytes_match_committed_result",
            sha256=hashlib.sha256(expected_bytes).hexdigest(),
        )
        qlog = page.locator("#protocol a").first
        qlog_path = await qlog.get_attribute("href")
        response = await context.request.get(origin + qlog_path)
        trace_name = qlog_path.rsplit("/", 1)[1]
        assert (
            await response.body()
            == (
                ROOT / "evidence" / "runs" / run_id / "traces" / trace_name
            ).read_bytes()
        )
        record("sanitized_native_qlog_download_matches_committed_bytes")

        # Drive all seven actual experiments through the browser controls.
        live_results = []
        for profile in [
            "baseline",
            "delay",
            "loss",
            "reorder",
            "outage",
            "blackhole",
            "cancel",
        ]:
            await page.locator("#profile").select_option(profile)
            async with page.expect_response(
                lambda response: response.url == origin + "/api/runs"
                and response.request.method == "POST"
            ) as started:
                await page.locator("#run").click()
            new_run = await (await started.value).json()
            await expect(page.locator("#run-id")).to_have_text(new_run["id"])
            await expect(page.locator("#run-type")).to_have_text("Sent just now.")
            await expect(page.locator("#verdict")).to_have_text(
                "Did what it should", timeout=12000
            )
            actual_id = await page.locator("#run-id").inner_text()
            payload = await (
                await context.request.get(origin + "/api/runs/" + actual_id)
            ).json()
            assert payload["run"]["result"]["profile"]["id"] == profile
            assert payload["run"]["result"]["passed"] is True
            live_results.append({"id": actual_id, "result": payload["run"]["result"]})
            record("actual_browser_" + profile + "_release_gates", run_id=actual_id)
            if profile == "outage":
                await page.screenshot(
                    path=str(screenshots / "live-execution.png"), full_page=True
                )

        await page.locator("#profile").select_option("blackhole")
        async with page.expect_response(
            lambda response: response.url == origin + "/api/runs"
            and response.request.method == "POST"
        ) as started:
            await page.locator("#run").click()
        new_run = await (await started.value).json()
        await expect(page.locator("#run-id")).to_have_text(new_run["id"])
        await expect(page.locator("#cancel")).to_be_visible()
        await page.locator("#cancel").click()
        await expect(page.locator("#verdict")).to_have_text("Stopped", timeout=12000)
        await expect(page.locator("#run")).to_be_enabled()
        record("live_run_cancellation_releases_single_run_admission")

        await page.locator("#help-toggle").click()
        await expect(page.locator("#boundaries")).to_be_visible()
        await expect(page.locator(".boundary-check")).to_have_count(6)
        record("scope_and_executed_boundary_drills_visible")
        await page.locator("#help-toggle").click()

        # Untrusted rendering fixture is browser-only, separate from captures.
        payload = await (
            await context.request.get(origin + "/api/runs/" + run_id)
        ).json()
        marker = '<img src=x onerror="window.__injected=true">'
        payload["run"]["profile"]["label"] = marker
        event = next(
            event
            for event in payload["events"]
            if event["kind"] == "handshake_authenticated"
        )
        event["reason"] = marker
        await page.route(
            "**/api/runs/" + run_id, lambda route: route.fulfill(json=payload)
        )
        await page.locator(f'[data-run-id="{run_id}"]').click()
        await expect(page.locator("#title")).to_have_text(marker)
        assert await page.evaluate("window.__injected === undefined")
        assert await page.locator("#title img").count() == 0
        await page.locator(f'#events tr[data-sequence="{event["sequence"]}"]').click()
        await expect(page.locator("#detail")).to_contain_text(marker)
        assert await page.locator("#detail img").count() == 0
        record("browser_only_html_like_capture_fields_render_as_text")
        await page.unroute("**/api/runs/" + run_id)

        outage = next(
            item for item in state["runs"] if item["profile"]["id"] == "outage"
        )
        await page.locator(f'[data-run-id="{outage["id"]}"]').click()
        await expect(page.locator("#title")).to_have_text("Cut off, then back")
        await page.set_viewport_size({"width": 390, "height": 844})
        assert await page.evaluate("document.documentElement.scrollWidth <= innerWidth")
        await expect(page.locator("#run")).to_be_visible()
        await page.screenshot(path=str(screenshots / "mobile.png"), full_page=True)
        record("390px_viewport_no_page_overflow_and_controls_visible")
        await page.emulate_media(reduced_motion="reduce")
        motion = await page.evaluate(
            "getComputedStyle(document.querySelector('#run')).transitionDuration"
        )
        assert motion == "0s"
        record("reduced_motion_disables_optional_transitions")
        await page.set_viewport_size({"width": 1440, "height": 1050})
        await page.reload()
        await expect(page.locator("#title")).to_have_text("Cut off, then back")
        record("recorded_library_reloads_from_persisted_artifacts")
        await page.set_viewport_size({"width": 390, "height": 844})
        await page.locator('a[href="/pigeons"]').click()
        await expect(page.locator("h1")).to_have_text("Send more pigeons")
        assert await page.evaluate("document.documentElement.scrollWidth <= innerWidth")
        assert await page.evaluate("document.fonts.check('900 20px Cut')")
        await expect(page.locator("#letter mark")).to_have_count(2)
        for bird in [0, 1]:
            await page.locator(f'.bird[data-i="{bird}"]').click()
        await expect(page.locator("#letter mark")).to_have_count(0)
        await expect(page.locator("#say")).to_contain_text("Nothing can bring")
        await page.locator('.bird[data-i="5"]').click()
        await expect(page.locator("#letter mark")).to_have_count(3)
        record("pigeon_page_loses_and_rebuilds_on_a_phone")
        assert not errors, errors
        record("no_uncaught_browser_errors")
        await context.close()
        await browser.close()
    report = {
        "checked_utc": datetime.now(timezone.utc).isoformat(),
        "browser": "Chromium via Playwright 1.58.0",
        "checks": CHECKS,
        "live_runs": live_results,
        "screenshots": sorted(p.name for p in screenshots.glob("*.png")),
        "fixture_boundary": "HTML-like values were injected only in a browser route response; original captures are unchanged.",
        "passed": True,
    }
    (output / "browser-checks.json").write_text(
        json.dumps(report, indent=2) + "\n", encoding="utf-8", newline="\n"
    )
    print(f"{len(CHECKS)} browser checks passed")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--url", default="http://127.0.0.1:8852")
    parser.add_argument("--binary", type=Path, default=ROOT / "runtime" / "pathlab.exe")
    parser.add_argument("--external", action="store_true")
    arguments = parser.parse_args()
    owned = None
    try:
        if not arguments.external:
            owned = subprocess.Popen(
                [
                    str(arguments.binary.resolve()),
                    "-serve",
                    "-listen",
                    arguments.url.removeprefix("http://"),
                    "-output",
                    "runtime/browser-runs",
                ],
                cwd=ROOT,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            for attempt in range(100):
                try:
                    with urllib.request.urlopen(
                        arguments.url + "/api/state", timeout=0.5
                    ):
                        break
                except OSError:
                    if owned.poll() is not None:
                        raise RuntimeError("owned server exited before ready")
                    time.sleep(0.1)
            else:
                raise RuntimeError("owned server did not become ready")
        asyncio.run(main(arguments))
    finally:
        if owned:
            owned.terminate()
            try:
                owned.wait(timeout=5)
            except subprocess.TimeoutExpired:
                owned.kill()
                owned.wait()
