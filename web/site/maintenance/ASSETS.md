# Asset provenance

The four snowstorm animation frames in `assets/` were generated for the original maintenance
project on October 13, 2026, using OpenAI's image-generation tool from an
OpenAI-native `gpt-5.6-sol` session. They depict a fictional pointed mountain
and a small wooden settlement during a snowstorm. The prompt did not request
the reproduction of any third-party artwork.

The generated PNG was delivered as a 2 × 2 sheet. The decoded source is
941 × 1672 pixels (the attachment preview reported a rounded width of 942
pixels) with SHA-256 digest
`76E83084F912D993636730C99DD53C4E6670EA4E07DC5BAB785484F19E33AB23`.
It was split in reading order using these source rectangles:

1. `frame-1.png`: x=0, y=0, width=470, height=836
2. `frame-2.png`: x=470, y=0, width=471, height=836
3. `frame-3.png`: x=0, y=836, width=470, height=836
4. `frame-4.png`: x=470, y=836, width=471, height=836

Each panel was resized with high-quality bicubic interpolation to the site's
640 × 1136 artwork canvas. The resulting SHA-256 digests are:

| File | SHA-256 |
| --- | --- |
| `frame-1.png` | `1E89E0DF4D619AAAF507D3BED8A9FC5FF7A171EA44368CBFA3CCB83E8395D820` |
| `frame-2.png` | `E27E9C8EF2335414BF592FDFB88282696F6515CDC16AF4D0D366728FD7FDC622` |
| `frame-3.png` | `97BDCB86CE14057DC226ECE7B90ABD7A6C45DE5DF776A3F7EF54D5AFB919C103` |
| `frame-4.png` | `758AD307A955157E418A11AC4744E4E32D7BA60B54AC04AB7F4AC1C550AA81E5` |

These files are distributed with the project under the repository's
GPL-3.0-only license. No third-party artwork is included in `assets/`.