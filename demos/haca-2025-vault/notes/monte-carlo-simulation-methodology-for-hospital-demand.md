---
title: "Monte Carlo Simulation Methodology for Hospital Demand"
type: concept
tags: ["monte carlo", "simulation", "data science"]
links: ["Demand and capacity modeling for acute care", "Hospital Demand Drivers: Demographic and Non-Demographic", "Queuing theory metrics for waiting lists"]
relationships: [{"target":"Queuing theory metrics for waiting lists","type":"mechanistic","explanation":"The left page describes a Monte Carlo simulation for generating probabilistic demand distributions (arrival rates) across hospital activity slices. The right page describes queuing theory metrics, specifically the 'load' metric, which is defined as the ratio of arrival rate to service rate. Mechanistically, the output of the demand model (arrival rate) serves as a critical input variable for the queuing theory analysis (load calculation). The simulation provides the stochastic numerator required to assess system stability and waiting list dynamics described in the right page.","significance":"This connection links predictive demand modelling with operational capacity planning. It suggests that probabilistic demand forecasts can be directly integrated into queuing metrics to provide a more robust assessment of future system pressure, moving beyond static point estimates to evaluate the likelihood of service rates being outpaced by arrivals.","pageHashes":["9199c594352364dd1b4ee5f3d81f0bc6b8e76ce002bf4cd3737d40e89c20be9b","2c326483662c801493e14f67f11ced9803ad547c89ed9679b7fdce260d2573b2"],"confirmedAt":"2026-10-22T11:03:13.836Z"}]
---

# Monte Carlo Simulation Methodology for Hospital Demand

The hospital demand model utilises a Monte Carlo simulation approach to generate a distribution of potential demand scenarios. Parameters within the model are assumed to be normally distributed for simplicity. The simulation runs 256 times, sampling parameters differently each time to calculate demand across various hospital activity slices, including inpatients, outpatients, and A&E.

Conceptually, the model operates at the row level, taking a year's worth of individual data rows and applying a multiplicative effect to scale them up or down. This scaling depends on individual characteristics such as age and health conditions, estimating whether there will be more or fewer people with that specific profile in the future. While the theoretical output is row-level, practical implementation aggregates this data to prevent server overload, allowing for the slicing and dicing of results for different analytical views. Hospital activity projections consider three main categories of change: demographic change (e.g., population growth and ageing), non-demographic change (e.g., new medical technologies and improved patient expectations), and mitigating activities or 'left shift' (e.g., reduced smoking rates or better care pathways for frail patients).

## Related

- [[Demand and capacity modeling for acute care]]
- [[Hospital Demand Drivers: Demographic and Non-Demographic]]
- [[Queuing theory metrics for waiting lists]]

## Sources

- [HACA2025 - Day 2 - Targeting Care/Advancing Analytics](<https://www.youtube.com/watch?v=Yj57ivJpKU4>); SHA-256: `e591c9686f34ff737103b33a17139437b0cb9605e387ac577930044d837f4b16` <!-- synthesis-source:e591c9686f34ff737103b33a17139437b0cb9605e387ac577930044d837f4b16 -->
