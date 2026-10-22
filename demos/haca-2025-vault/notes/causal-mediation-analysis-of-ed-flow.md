---
title: "Causal Mediation Analysis of ED Flow"
type: concept
tags: ["methodology", "causal mediation", "healthcare operations"]
links: ["Impact of Strikes on Emergency Department Durations", "Theorized Mechanisms for ED Duration Changes", "Excess Impacts dashboard for ED monitoring", "Statistical modeling of boarding-related harm"]
relationships: [{"target":"Excess Impacts dashboard for ED monitoring","type":"mechanistic","explanation":"The 'Excess Impacts dashboard' (right) uses a counterfactual 'what-if' analysis to compare actual operational impacts against a scenario where boarding times are kept under one hour. The 'Causal Mediation Analysis of ED Flow' (left) identifies 'bed occupancy' as a specific mediator that explains minutes of duration reduction during strikes. The dashboard's counterfactual lever (boarding times) directly targets the mechanism (bed occupancy) identified by the mediation analysis as the primary bottleneck for ED flow.","significance":"This suggests the dashboard is a practical operational tool designed to test and visualise the specific causal mechanisms (e.g., bed occupancy) identified by the research, facilitating data-driven decision-making for managers.","pageHashes":["53abf777c8fc738f91609a02f3bf8ff3cde0f4adddece36108582bb624c27a27","bc70a15b86ba49dd736bf88102b129a564632d6d139b844704eb315b962b3402"],"confirmedAt":"2026-10-21T13:53:14.482Z"},{"target":"Statistical modeling of boarding-related harm","type":"analogous","explanation":"Both pages describe advanced statistical methodologies used to isolate specific causal effects within complex NHS operational data. The left page details causal mediation analysis using accelerated failure time models to attribute ED duration changes to specific mechanisms (e.g., bed occupancy) during strikes. The right page describes regression analysis to isolate the association between boarding exposure and patient outcomes (e.g., mortality) by controlling for confounders. Both approaches share the methodological goal of distinguishing direct/indirect effects from background noise and confounding variables in healthcare system performance.","significance":"Identifies a shared methodological paradigm across different operational challenges (strikes vs. boarding). This suggests that expertise in one area (mediation analysis for flow) may be transferable to the other (regression for harm), supporting cross-training or unified analytical standards within NHS data science teams.","pageHashes":["53abf777c8fc738f91609a02f3bf8ff3cde0f4adddece36108582bb624c27a27","d371fff4d5ddcec50fc3e7a3efa1e6315e85431d5ed7ca1aee3f28fe3c92896b"],"confirmedAt":"2026-10-22T11:03:13.829Z"}]
---

# Causal Mediation Analysis of ED Flow

To understand the drivers behind changes in emergency department durations during strikes, a causal mediation analysis was conducted. The study aimed to distinguish between direct effects, such as staff absence and cover, and indirect effects resulting from other operational changes. The methodology involved generating theories through steering group discussions, descriptive analysis, and staff interviews. Data was appended to test these theories where possible, while untestable theories served as contextual factors.

The analysis used an accelerated failure time model to estimate impacts while controlling for covariants such as age, sex, acuity, chief complaint, time of day, weekend or weekday status, season, and specific ED provider. The objective was to determine if strikes led to changes in a mediator, and if those changes subsequently led to changes in ED duration. This method allowed researchers to attribute specific minutes of duration reduction to particular mechanisms, such as bed occupancy, while controlling for other factors.

## Related

- [[Impact of Strikes on Emergency Department Durations]]
- [[Theorized Mechanisms for ED Duration Changes]]
- [[Excess Impacts dashboard for ED monitoring]]
- [[Statistical modeling of boarding-related harm]]

## Sources

- [HACA2025 - Day 1- Improving System Flow](<https://www.youtube.com/watch?v=QZ04scthvSg>); SHA-256: `e40025cc033d58ebc7da13c61995ba03b5fdae23b6fc51313fc734870f34a5b2` <!-- synthesis-source:e40025cc033d58ebc7da13c61995ba03b5fdae23b6fc51313fc734870f34a5b2 -->
