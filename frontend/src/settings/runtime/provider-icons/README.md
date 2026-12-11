# Model picker provider icons

- [Caelis](https://caelis.dev/) uses the homepage header's `svg.brand-symbol` with `viewBox="0 0 40 40"`. The packaged SVG keeps the original paths, stroke widths and circle and adds the XML namespace. The UI uses it as a mask so it follows the text color.
- [Codex](https://openai.com/codex/) uses the full-color Codex app icon from the official product page. The packaged PNG is the [256-pixel variant served by OpenAI's image CDN](https://images.ctfassets.net/kftzwdyauwt9/YgXvGzKvVcDvpJGOFyroe/777616dd860276400c9c955688dce373/codex-app.png.png?w=256).
- [Google Antigravity](https://antigravity.google/press/) uses Google's [full-color press icon](https://antigravity.google/assets/image/brand/antigravity-icon__full-color.svg) with its original gradients and proportions.

The build embeds these files locally. The marks identify their respective products and belong to their owners.
