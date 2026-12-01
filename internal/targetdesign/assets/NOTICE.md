# IBM architecture assets

Source: https://github.com/IBM-Cloud/architecture-icons
Revision: 32d9c311b0dadb95f0fe4fa88b27f3af41c1dbc5

The SVG files below svg/ are unchanged copies of that repository's files, retaining
original filenames and metadata. Their paths and SHA256 digests are recorded in
rules/target_design_icons.json at this project's root. IBM publishes these assets
for customer/partner architecture diagrams; IBM names and marks belong to IBM.
No new license or certification is asserted by this project.

The generic IBM location glyph is used for both Region and Zone, identified by
separate text labels. group--security is used for security-group membership.
All other roles use the corresponding named IBM SVG. IBM notes that its SVG
catalog is being updated; this bundle does not claim to be the latest Draw.io set.

The default renderer embeds these local SVGs without network requests. Explicit
IBM_ICON_DIR configuration overrides the bundle and retains checksum, containment,
size and SVG safety validation. Missing or rejected overrides use labeled fallbacks.
