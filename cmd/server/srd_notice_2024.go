package main

// The SRD 5.2.1's attribution statement (its Legal Information page): the one wording every page, document and reply that shows rules
// text carries, exactly as the SRD asks, and no other attribution to its publisher. The site footer (pageTemplate) shows it on every framed
// page (the Universe, the API docs, About); the Table, Characters and Home pages read it from the page data (srdNotice); the API document's
// info and the Universe's JSON carry the plain text. Go: TestSRDAttributionWhereRulesTextShows.

// srdAttribution: the statement as plain text.
const srdAttribution = "This work includes material from the System Reference Document 5.2.1 (\u201cSRD 5.2.1\u201d) by Wizards of the Coast LLC, " +
	"available at https://www.dndbeyond.com/srd. The SRD 5.2.1 is licensed under the Creative Commons Attribution 4.0 International License, " +
	"available at https://creativecommons.org/licenses/by/4.0/legalcode."

// srdAttributionHTML: the same statement for a page, its two addresses as links.
const srdAttributionHTML = `This work includes material from the System Reference Document 5.2.1 (&ldquo;SRD 5.2.1&rdquo;) by Wizards of the Coast LLC, ` +
	`available at <a href="https://www.dndbeyond.com/srd">https://www.dndbeyond.com/srd</a>. The SRD 5.2.1 is licensed under the Creative ` +
	`Commons Attribution 4.0 International License, available at <a href="https://creativecommons.org/licenses/by/4.0/legalcode">https://creativecommons.org/licenses/by/4.0/legalcode</a>.`
