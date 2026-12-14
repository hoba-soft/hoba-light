# Pull requests

- Use the version in the PR title as the CHANGELOG.md heading from the first
  change (for example, `## 1.9.0`). Update that section in every PR. Review the
  full diff against the target branch, correct stale entries, merge duplicates
  and include upgrade steps, compatibility changes and new defaults.
- Before opening or updating a release PR into main, check the cumulative
  changes since the last release. Use the reviewed changelog section as the
  basis for the PR body. Add verification results and any remaining limitations.
- Add the release date to that heading when the release date is confirmed.
- Update the Homebrew tap only after the new version is released from main.
- Keep a single non-empty `## X.Y.Z (YYYY-MM-DD)` section for each release.
  The publisher reads that section from the release commit. Verify the GitHub
  release description matches it after publishing, including draft retries.
