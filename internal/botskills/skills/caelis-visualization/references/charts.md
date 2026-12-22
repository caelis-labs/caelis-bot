# Charts

Use LineChart for trends, BarChart for amounts and PieChart for shares.
Use `values` for a single line or bar series, or `series` for up to six named
series. Match each numeric array to `categories` in length and order. For
13–60 points, put the labels and numbers directly in the chart. Keep units
in `unit`, outside the numbers. Use non-negative pie slices with a positive total.

```text
Daily rides doubled from Monday to Wednesday.

<a2ui>
root = LineChart(title="Rides",categories=["Mon","Tue","Wed"],values=[4,6,8])
</a2ui>
```

```text
The morning route is shorter on both days.

<a2ui>
root = BarChart(categories=["Sat","Sun"],series=[{name:"Morning",values:[4,5]},{name:"Evening",values:[6,8]}],unit="km")
</a2ui>
```

```text
Three of the four riders prefer the lake.

<a2ui>
root = PieChart(slices=[{label:"Lake",value:3},{label:"Park",value:1}],donut=true)
</a2ui>
```
