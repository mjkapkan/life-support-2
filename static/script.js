document.addEventListener('DOMContentLoaded', () => {
    // --- Elements ---
    const temperatureDisplay = document.getElementById('temperatureDisplay');
    const lastUpdatedDisplay = document.getElementById('lastUpdated');
    const connectionStatus = document.getElementById('connectionStatus');
    const resolutionRadios = document.querySelectorAll('input[name="resolution"]');
    const startDateInput = document.getElementById('startDate');
    const endDateInput = document.getElementById('endDate');
    const applyDateRangeButton = document.getElementById('applyDateRange');
    const themeToggleBtn = document.getElementById('themeToggle');
    const themeIcon = document.getElementById('themeIcon');

    // --- State ---
    let temperatureChart = null;
    const allThemes = ['light', 'dark', 'sunlight-warmth', 'morning-mist', 'grape-jelly', 'mint-chocolate', 'candy-apple'];

    // --- Cookie Helpers ---
    function setCookie(name, value, days) {
        let expires = "";
        if (days) {
            const date = new Date();
            date.setTime(date.getTime() + (days * 24 * 60 * 60 * 1000));
            expires = "; expires=" + date.toUTCString();
        }
        document.cookie = name + "=" + (value || "") + expires + "; path=/; SameSite=Lax";
    }

    function getCookie(name) {
        const nameEQ = name + "=";
        const ca = document.cookie.split(';');
        for (let i = 0; i < ca.length; i++) {
            let c = ca[i];
            while (c.charAt(0) === ' ') c = c.substring(1, c.length);
            if (c.indexOf(nameEQ) === 0) return c.substring(nameEQ.length, c.length);
        }
        return null;
    }

    // --- Theme Logic ---
    function applyTheme(theme) {
        const html = document.documentElement;
        html.setAttribute('data-theme', theme);
        html.setAttribute('data-bs-theme', theme); 
        
        // Update Icon based on whether the theme is generally 'dark' or 'light'
        if (theme.includes('dark') || theme.includes('jelly') || theme.includes('chocolate') || theme.includes('apple')) {
            themeIcon.className = 'bi bi-sun-fill';
        } else {
            themeIcon.className = 'bi bi-moon-stars-fill';
        }

        if (temperatureChart) {
            updateChartTheme(theme);
        }
        setCookie('user_theme', theme, 365);
    }

    function toggleTheme() {
        const currentTheme = document.documentElement.getAttribute('data-theme');
        const currentIndex = allThemes.indexOf(currentTheme);
        const nextIndex = (currentIndex + 1) % allThemes.length;
        applyTheme(allThemes[nextIndex]);
    }

    function initTheme() {
        const savedTheme = getCookie('user_theme');
        if (savedTheme && allThemes.includes(savedTheme)) {
            applyTheme(savedTheme);
        } else {
            // Apply default theme based on system preference or 'light' if not found
            if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
                applyTheme('dark');
            } else {
                applyTheme('light');
            }
        }
    }

    // --- Chart Styling ---
    function getChartColors(theme) {
        const isDark = theme === 'dark';
        return {
            grid: isDark ? 'rgba(255, 255, 255, 0.1)' : 'rgba(0, 0, 0, 0.05)',
            text: isDark ? '#98989d' : '#8e8e93',
            tooltipBg: isDark ? '#2c2c2e' : '#ffffff',
            tooltipText: isDark ? '#ffffff' : '#000000',
            borderColor: '#007aff'
        };
    }

    function updateChartTheme(theme) {
        if (!temperatureChart) return;
        const colors = getChartColors(theme);
        
        temperatureChart.options.scales.x.ticks.color = colors.text;
        temperatureChart.options.scales.y.grid.color = colors.grid;
        temperatureChart.options.scales.y.ticks.color = colors.text;
        temperatureChart.options.plugins.tooltip.backgroundColor = colors.tooltipBg;
        temperatureChart.options.plugins.tooltip.titleColor = colors.tooltipText;
        temperatureChart.options.plugins.tooltip.bodyColor = colors.tooltipText;
        temperatureChart.update('none'); 
    }

    // --- Chart Creation ---
    function initChart() {
        const ctx = document.getElementById('temperatureChart').getContext('2d');
        const currentTheme = document.documentElement.getAttribute('data-theme') || 'light';
        const colors = getChartColors(currentTheme);

        const gradient = ctx.createLinearGradient(0, 0, 0, 400);
        gradient.addColorStop(0, 'rgba(0, 122, 255, 0.5)');
        gradient.addColorStop(1, 'rgba(0, 122, 255, 0.0)');

        temperatureChart = new Chart(ctx, {
            type: 'line',
            data: {
                datasets: [{
                    label: 'Temperature',
                    data: [],
                    borderColor: colors.borderColor,
                    backgroundColor: gradient,
                    borderWidth: 2,
                    pointRadius: 0,
                    pointHoverRadius: 4,
                    tension: 0.4,
                    fill: true
                }]
            },
            options: {
                responsive: true,
                maintainAspectRatio: false,
                // Standard, smooth animation settings
                animation: {
                    duration: 750,
                    easing: 'easeOutQuart'
                },
                interaction: { mode: 'index', intersect: false },
                plugins: {
                    legend: { display: false },
                    tooltip: {
                        backgroundColor: colors.tooltipBg,
                        titleColor: colors.tooltipText,
                        bodyColor: colors.tooltipText,
                        borderColor: 'rgba(0,0,0,0.1)',
                        borderWidth: 1,
                        padding: 10,
                        callbacks: {
                            title: function(context) {
                                return new Date(context[0].parsed.x).toLocaleString(undefined, {
                                    month: 'short', day: 'numeric', hour: '2-digit', minute:'2-digit'
                                });
                            },
                            label: function(context) {
                                return ` ${context.parsed.y.toFixed(1)} °C`;
                            }
                        }
                    }
                },
                scales: {
                    x: {
                        type: 'time',
                        time: { unit: 'minute', parser: 'iso' }, // Default init
                        adapters: { date: { zone: 'UTC' } },
                        grid: { display: false },
                        ticks: { color: colors.text, maxRotation: 0, autoSkip: true, maxTicksLimit: 6 },
                        border: { display: false }
                    },
                    y: {
                        position: 'right',
                        grid: { color: colors.grid, borderDash: [5, 5] },
                        ticks: { color: colors.text },
                        border: { display: false }
                    }
                }
            }
        });
    }

    // --- Core Logic ---
    function formatLocalDateTime(date) {
        const year = date.getFullYear();
        const month = (date.getMonth() + 1).toString().padStart(2, '0');
        const day = date.getDate().toString().padStart(2, '0');
        const hours = date.getHours().toString().padStart(2, '0');
        const minutes = date.getMinutes().toString().padStart(2, '0');
        return `${year}-${month}-${day}T${hours}:${minutes}`;
    }

    async function fetchTemperature() {
        try {
            const response = await fetch('/api/temperature');
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            const data = await response.json();
            
            if (data && typeof data.temperature === 'number') {
                temperatureDisplay.textContent = data.temperature.toFixed(1);
                lastUpdatedDisplay.textContent = `Updated ${new Date().toLocaleTimeString([], {hour: '2-digit', minute:'2-digit'})}`;
                temperatureDisplay.classList.remove('text-danger');
                if(connectionStatus) {
                    connectionStatus.className = "badge bg-success bg-opacity-10 text-success rounded-pill px-2 mt-1";
                    connectionStatus.textContent = "Live";
                }
            }
        } catch (error) {
            console.error('Fetch error:', error);
            if(connectionStatus) {
                connectionStatus.className = "badge bg-danger bg-opacity-10 text-danger rounded-pill px-2 mt-1";
                connectionStatus.textContent = "Offline";
            }
        }
    }

    async function fetchAndRenderHistory(isUserInteraction = false) {
        let startTime, endTime, apiResolution, chartTimeUnit;
        
        const currentSelectedRes = document.querySelector('input[name="resolution"]:checked').value;

        // Reset UI if user clicked manually
        if (isUserInteraction) {
            startDateInput.value = '';
            endDateInput.value = '';
            const collapseElement = document.getElementById('customDateCollapse');
            if (collapseElement && collapseElement.classList.contains('show')) {
                 const bsCollapse = bootstrap.Collapse.getInstance(collapseElement);
                 if(bsCollapse) bsCollapse.hide();
            }
        }

        if (startDateInput.value && endDateInput.value) {
            startTime = new Date(startDateInput.value);
            endTime = new Date(endDateInput.value);
            chartTimeUnit = 'minute'; 
            apiResolution = 'minute';
        } else {
            endTime = new Date();
            startTime = new Date();
            apiResolution = currentSelectedRes;

            switch (currentSelectedRes) {
                case 'minute': // 1 Hour
                    startTime.setMinutes(endTime.getMinutes() - 60); 
                    chartTimeUnit = 'minute'; 
                    apiResolution = 'minute';
                    break;
                case 'hour': // 24 Hours
                    startTime.setHours(endTime.getHours() - 24); 
                    chartTimeUnit = 'hour'; // Visual granularity
                    apiResolution = 'minute'; // Data granularity
                    break;
                case 'day': // 7 Days
                    startTime.setDate(endTime.getDate() - 7); 
                    chartTimeUnit = 'day'; 
                    apiResolution = 'hour'; 
                    break;
                case 'month': // 30 Days
                    startTime.setMonth(endTime.getMonth() - 1); 
                    chartTimeUnit = 'day'; 
                    apiResolution = 'day'; 
                    break;
            }
            startDateInput.value = formatLocalDateTime(startTime);
            endDateInput.value = formatLocalDateTime(endTime);
        }

        const url = `/api/history?resolution=${apiResolution}&start=${startTime.toISOString()}&end=${endTime.toISOString()}`;

        try {
            const response = await fetch(url);
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            const historyData = await response.json();
            const chartData = historyData.map(d => ({x: d.timestamp * 1000, y: d.temperature}));

            if (temperatureChart) {
                // --- SEAMLESS UPDATE LOGIC ---
                // We do NOT destroy the chart.
                // We update the configuration FIRST to prepare the transition.
                
                // 1. Set the granular Unit (Minute, Hour, Day)
                temperatureChart.options.scales.x.time.unit = chartTimeUnit;
                
                // 2. Explicitly set Min/Max to prevent 'flying' points
                temperatureChart.options.scales.x.min = startTime.valueOf();
                temperatureChart.options.scales.x.max = endTime.valueOf();

                // 3. Swap the data
                temperatureChart.data.datasets[0].data = chartData;

                // 4. Update
                // 'none' for auto-refresh to prevent wobbling
                // 'default' (undefined) for interactions to allow smoothing
                const mode = isUserInteraction ? undefined : 'none';
                temperatureChart.update(mode);
            }

        } catch (error) {
            console.error('History error:', error);
        }
    }

    // --- Initialization ---
    initTheme();
    initChart(); // Initialize once
    
    // Listeners
    themeToggleBtn.addEventListener('click', toggleTheme);
    resolutionRadios.forEach(radio => {
        radio.addEventListener('change', () => fetchAndRenderHistory(true));
    });
    applyDateRangeButton.addEventListener('click', () => fetchAndRenderHistory(true));

    // Loops
    fetchTemperature();
    fetchAndRenderHistory(true); 
    
    setInterval(fetchTemperature, 10000); 
    setInterval(() => fetchAndRenderHistory(false), 30000); 
});