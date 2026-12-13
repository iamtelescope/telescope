# Telescope documentation

[![Built with Starlight](https://astro.badg.es/v2/built-with-starlight/tiny.svg)](https://starlight.astro.build)

The source of [docs.iamtelescope.net](https://docs.iamtelescope.net): an
[Astro](https://astro.build) site with [Starlight](https://starlight.astro.build).
The pages are in `src/content/docs/`, and the sidebar is in `astro.config.mjs`.

It is an npm project of its own. Run `npm install` in this folder one time,
then use the make targets from the root of the repository:

```sh
make run-docs     # local preview (astro dev)
make build-docs   # build the site into docs/dist
make fmt-docs     # format with prettier
```

The build fails on a sidebar entry without a page. CI runs the same build on
every pull request.
